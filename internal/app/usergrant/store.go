// 额外额度的读写与缓存（多批次版，2026-11-25 改造）。
// 详细决策记录已移入知识库与提交说明。
package usergrant

import (
	"aiapigo/internal/mydb"
	"encoding/json"
	"strings"
	"time"
)

// Store 额外额度存储（依赖注入 App 的 DB / 缓存，避免包间循环引用）
type Store struct {
	DB *mydb.Pool
	// L1 进程内缓存（由 app 包注入，实现见 app.ttlCache）
	L1Cache L1
	// Redis 缓存（可为 nil，nil 时只用 L1 + DB）
	Redis Redis
	// Now 当前时间（可注入以便测试）
	Now func() time.Time
}

// L1 进程内缓存最小接口（app.ttlCache 满足它）
type L1 interface {
	Get(key string) (any, bool)
	Set(key string, val any, ttl time.Duration)
	Del(key string)
}

// Redis 缓存最小接口（app 的 Redis 客户端满足它）
type Redis interface {
	Get(key string) (string, error)
	SetEX(key string, sec int, val string) error
	Del(key string) error
}

const (
	l1TTL          = 3 * time.Second
	redisTTL       = 5
	cacheKeyPrefix = "grant:user:"
)

// GetSet 读取某用户的**全部**额度批次
// 详细决策记录已移入知识库与提交说明。
func (s *Store) GetSet(userID int) *GrantSet {
	if userID <= 0 {
		return NewGrantSet(nil)
	}
	key := cacheKey(userID)

	// L1
	if s.L1Cache != nil {
		if v, ok := s.L1Cache.Get(key); ok {
			if gs, ok := v.(*GrantSet); ok {
				return gs
			}
		}
	}
	// Redis
	if s.Redis != nil {
		if cached, err := s.Redis.Get(key); err == nil && cached != "" {
			var list []*Grant
			if json.Unmarshal([]byte(cached), &list) == nil {
				gs := NewGrantSet(list)
				if s.L1Cache != nil {
					s.L1Cache.Set(key, gs, l1TTL)
				}
				return gs
			}
		}
	}
	// DB
	if s.DB == nil {
		return NewGrantSet(nil)
	}
	// kind 必须带上：限速判定（app/rpmtier.go）要区分赠送/付费，
// 详细决策记录已移入知识库与提交说明。
	rows, err := s.DB.Query(
		`SELECT id, user_id, tier_mask, token_limit, token_used, deduct_mode, expire_at, enabled, kind, remark,
		        token_limit_hit, token_limit_miss, token_limit_out,
		        token_used_hit, token_used_miss, token_used_out,
		        pause_state, pause_at, pause_reason, pause_base_out, suspicious, suspicious_at,
		        token_used_peak
		 FROM user_extra_grant_batches WHERE user_id = ? ORDER BY id ASC`, userID)
	if err != nil {
		// 查库失败按「无额度」处理：出错方向永远是「少放行」，
		// 绝不能因为 DB 抖动就把额度当成有效（那是越权）。
		return NewGrantSet(nil)
	}
	list := make([]*Grant, 0, len(rows))
	for _, row := range rows {
		list = append(list, grantFromRow(row))
	}
	gs := NewGrantSet(list)
	s.cacheSet(userID, gs)
	return gs
}

// Get 读取某用户的「聚合视图」（兼容既有单份调用点）
// 详细决策记录已移入知识库与提交说明。
func (s *Store) Get(userID int) *Grant {
	gs := s.GetSet(userID)
	if gs.Len() == 0 {
		return nil
	}
	now := s.now()
	// 没有任何有效批次时，返回 nil 还是「最后一份已失效」？
// 详细决策记录已移入知识库与提交说明。
	agg := gs.Aggregate(now)
	if agg == nil {
		// 全部失效：仍返回 nil。但展示层需要「历史存在」信息时用 GetSet。
		return nil
	}
	return agg
}

// now 取当前时间（Now 未注入时用系统时间）
func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// grantFromRow 行 → Grant（字段名与 SQL 列逐字一致）
func grantFromRow(row map[string]any) *Grant {
	g := &Grant{
		ID:         asInt(row["id"]),
		UserID:     asInt(row["user_id"]),
		TierMask:   asInt(row["tier_mask"]),
		TokenLimit: asInt64(row["token_limit"]),
		TokenUsed:  asInt64(row["token_used"]),
		// 分项六列：列不存在（迁移未跑）时 asInt64 返回 0，
		// 该批次自动落进「历史包」分支 —— 出错方向是沿用旧口径，
		// 而不是把一份老包当成「三项全无额度」直接判定用尽。
		TokenLimitHit:  asInt64(row["token_limit_hit"]),
		TokenLimitMiss: asInt64(row["token_limit_miss"]),
		TokenLimitOut:  asInt64(row["token_limit_out"]),
		TokenUsedHit:   asInt64(row["token_used_hit"]),
		TokenUsedMiss:  asInt64(row["token_used_miss"]),
		TokenUsedOut:   asInt64(row["token_used_out"]),
		DeductMode:     NormalizeDeductMode(asInt(row["deduct_mode"])),
		// 列缺失/空串一律回落 gift（NormalizeGrantKind 内收口）：
		// 迁移未跑完或老缓存里没有该字段时，方向必须是「不提速」。
		Kind:    NormalizeGrantKind(asString(row["kind"])),
		Enabled: asInt(row["enabled"]) == 1,
		Remark:  asString(row["remark"]),
		// 输出防护六列（grant_pause.go）。列不存在时 asInt 返回 0、
		// asString 返回空串，等价于「从未暂停/从未可疑」——方向安全：
		// 迁移未跑完的窗口里，包照常可用，不会因为读不到状态而集体停用。
		Paused:       asInt(row["pause_state"]) == 1,
		PauseAt:      asString(row["pause_at"]),
		PauseReason:  asString(row["pause_reason"]),
		PauseBaseOut: asInt64(row["pause_base_out"]),
		Suspicious:   asInt(row["suspicious"]) == 1,
		SuspiciousAt: asString(row["suspicious_at"]),
		// 峰时已用（列缺失时 asInt64 返回 0 = 从未在峰时用过，
		// 方向安全：迁移未跑完的窗口里约束不生效，而不是把额度全锁死）
		TokenUsedPeak: asInt64(row["token_used_peak"]),
	}
	if v := row["expire_at"]; v != nil {
		g.ExpireAt = asString(v)
	}
	return g
}

// cacheSet 写入两层缓存
func (s *Store) cacheSet(userID int, gs *GrantSet) {
	key := cacheKey(userID)
	if s.L1Cache != nil {
		s.L1Cache.Set(key, gs, l1TTL)
	}
	if s.Redis != nil {
		if b, err := json.Marshal(gs.Grants); err == nil {
			s.Redis.SetEX(key, redisTTL, string(b))
		}
	}
}

// Invalidate 失效某用户的额度缓存（写操作后必须调用）
func (s *Store) Invalidate(userID int) {
	key := cacheKey(userID)
	if s.L1Cache != nil {
		s.L1Cache.Del(key)
	}
	if s.Redis != nil {
		s.Redis.Del(key)
	}
}

// ---- 合并自 store_part2.go ----

// 本文件由 store.go 按职责拆分而来（原文件超 200 行硬上限）。

// AddBatch 新增一份额度（**追加**，不覆盖已有的任何一份）
// 详细决策记录已移入知识库与提交说明。
func (s *Store) AddBatch(g *Grant) error {
	if s.DB == nil || g == nil || g.UserID <= 0 {
		return nil
	}
	enabled := 0
	if g.Enabled {
		enabled = 1
	}
	var expire any
	if strings.TrimSpace(g.ExpireAt) != "" {
		expire = strings.TrimSpace(g.ExpireAt)
	}
	// 具体的 INSERT 在 store_orderno.go：那里要按 order_no 列是否存在降级
	// （迁移窗口里无条件写新列会让**所有发包失败**，用户付了钱拿不到货）。
	if err := s.AddBatchRow(g, expire, enabled); err != nil {
		return err
	}
	s.Invalidate(g.UserID)
	return nil
}

// mirrorLimit 落库时 token_limit 该写的值
// 详细决策记录已移入知识库与提交说明。
func mirrorLimit(g *Grant) int64 {
	if g.HasParts() {
		return g.TokenLimitHit + g.TokenLimitMiss + g.TokenLimitOut
	}
	return g.TokenLimit
}

// UpdateBatch 修改**指定批次**的配置（不改 token_used）
//
// 刻意不覆盖 token_used：管理员改一下扣费模式/额度上限就白送一整份额度，
// 那是漏洞。要改已用量走 SetUsed。
func (s *Store) UpdateBatch(g *Grant) error {
	if s.DB == nil || g == nil || g.ID <= 0 {
		return nil
	}
	enabled := 0
	if g.Enabled {
		enabled = 1
	}
	var expire any
	if strings.TrimSpace(g.ExpireAt) != "" {
		expire = strings.TrimSpace(g.ExpireAt)
	}
	// kind 一并写：管理员把「赠送」改成「付费」是本次改造的常规操作
	// （用户补款后升级为付费包），漏写会让界面上的改动静默失效。
	// 分项三列一并写：管理员把一份历史包「补上分项额度」是本次改造的
	// 常规操作，漏写会让界面上的改动静默失效（包继续按单列口径扣）。
	if _, _, err := s.DB.Exec(
		`UPDATE user_extra_grant_batches
		 SET tier_mask = ?, token_limit = ?, deduct_mode = ?, kind = ?, expire_at = ?, enabled = ?, remark = ?,
		     token_limit_hit = ?, token_limit_miss = ?, token_limit_out = ?
		 WHERE id = ?`,
		g.TierMask, mirrorLimit(g), int(g.DeductMode), NormalizeGrantKind(g.Kind), expire, enabled,
		truncate(g.Remark, 200),
		g.TokenLimitHit, g.TokenLimitMiss, g.TokenLimitOut, g.ID); err != nil {
		return err
	}
	s.Invalidate(g.UserID)
	return nil
}

// DeleteBatch 删除指定批次（收回某一批，其它批不受影响）
func (s *Store) DeleteBatch(userID, batchID int) error {
	if s.DB == nil || userID <= 0 || batchID <= 0 {
		return nil
	}
	if _, _, err := s.DB.Exec(
		"DELETE FROM user_extra_grant_batches WHERE id = ? AND user_id = ?", batchID, userID); err != nil {
		return err
	}
	s.Invalidate(userID)
	return nil
}

// DeleteAll 删除某用户的**全部**批次（彻底收回额外额度）
func (s *Store) DeleteAll(userID int) error {
	if s.DB == nil || userID <= 0 {
		return nil
	}
	if _, _, err := s.DB.Exec("DELETE FROM user_extra_grant_batches WHERE user_id = ?", userID); err != nil {
		return err
	}
	s.Invalidate(userID)
	return nil
}

// Expired 该份额度是否已过期（expire_at 为空 = 永不过期）
//
// 过期判定放在读时计算而不是靠定时任务：定时任务挂了会导致过期额度
// 永久有效（越权），而读时计算最多多生效几秒，出错方向是「少放行」。
func (g *Grant) Expired(now time.Time) bool {
	if g == nil {
		return false
	}
	s := strings.TrimSpace(g.ExpireAt)
	if s == "" {
		return false
	}
	// 兼容 "2006-01-02 15:04:05" 与纯日期两种写法
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, now.Location()); err == nil {
			return now.After(t)
		}
	}
	// 解析不了按已过期处理：宁可收回权限，也不能让脏数据变成永久授权
	return true
}

// truncate 截断字符串到 n 个字符（按 rune 计，避免把中文截半个）
func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
