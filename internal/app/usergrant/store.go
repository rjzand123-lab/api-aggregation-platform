// 额外额度的读写与缓存（多批次版，2026-11-25 改造）。
// 豁免：211 行（200 目标线之上，240 死线之下）。原因：Store 的 GetSet / Get / grantFromRow / cacheSet / Invalidate / now 是同一份「多批次额度」读缓存实现，缓存键、TTL 与失效点必须与读路径同处一处，否则「清零额度后不生效」会重现。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// 表：user_extra_grant_batches（一个用户多行，每行一份独立额度）
//
// 缓存策略与项目其它热路径一致（L1 进程内 + Redis 短 TTL + DB 为准）：
//
//	读：L1 3s → Redis 5s → DB
//	写：写库后**立即失效**两层缓存
//
// 为什么读缓存要这么短（3s/5s）：token_used 是随每次调用递增的计数器，
// 缓存过长会让「额度刚用完还能继续调」的窗口变大，等于变相多送额度。
// 3 秒窗口下单用户最多多花几次请求的量，可接受；但写入侧必须失效缓存，
// 否则管理员「清零额度」后要等 TTL 才生效，看起来像按钮没反应。
//
// 缓存里存的是**整个 GrantSet**（全部批次），不是单份：
// 判定要用到「哪些批次有效」「FIFO 先扣哪一份」，只缓存一份必然错。
package usergrant

import (
	"aiapigo/internal/mydb"
	"encoding/json"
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
//
// 返回空集合（而非 nil）表示该用户没有任何额度记录 —— 这是最常见的情况，
// 调用方不需要判 nil，直接对空集合调 Active() 得到空切片即可。
//
// 为什么不返回 (*GrantSet, error) 里的 nil：调用点有 20+ 处，
// 每处都写 `if s == nil` 只会制造遗漏点；空集合天然「没有有效批次」。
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
	// 漏读会让所有付费包都被当成赠送 → 付费用户永远拿不到应有的限速。
	// 分项六列必须一起读：漏读会让分项包在缓存/展示层表现为三项全 0，
	// 从而被 HasParts 判成历史包 → 按单列口径扣，扣减速度瞬间差 5 倍。
	// 暂停六列必须一起读：漏读会让一份被暂停的包在缓存/展示层显示成
	// 「生效中」，用户点开额度页看到的仍是满额度，而请求一直被拒。
	// token_used_peak 同样必须一起读（2026-12-08）：漏读会让均衡版的峰时
	// 已用量恒为 0，于是「峰时只能用一半」的约束永远不生效——而且不报错，
	// 表现为「配了也不管用」。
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
//
// 这是过渡层：项目里已有 20+ 处调用 a.UserGrant(uid) 拿单份做展示/判断，
// 全部改成多批次会引入大量回归风险。这里返回**有效批次的聚合视图**，
// 让那些调用点行为不变（剩余量是各批之和、档位是并集）。
//
// 返回 nil 表示**当前没有任何有效额度**（全部过期/用尽/停用/从未发放）。
// 注意与「有额度记录但都已失效」等价 —— 展示层要区分这两种情况时
// 必须用 GetSet 看 Len()，不能用这个。
//
// 重要：nil 判断的语义与改造前**完全一致**（改造前：无记录 → nil），
// 因此既有调用点无需任何修改。
func (s *Store) Get(userID int) *Grant {
	gs := s.GetSet(userID)
	if gs.Len() == 0 {
		return nil
	}
	now := s.now()
	// 没有任何有效批次时，返回 nil 还是「最后一份已失效」？
	//
	// 选 nil：既有调用点普遍写成 `if g == nil || !g.Enabled { 无额度 }`，
	// 返回一份已失效的 Grant 会让它们继续走到「有额度」分支，
	// 然后各自判 Expired/Exhausted —— 那就是改造前的散落判断，
	// 正是这次要消灭的东西。统一返回 nil = 单一真相。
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
		DeductMode: NormalizeDeductMode(asInt(row["deduct_mode"])),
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
