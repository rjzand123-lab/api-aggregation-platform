// 本文件由 store.go 按职责拆分而来（原文件超 200 行硬上限）。
package usergrant

import (
	"strings"
	"time"
)

// AddBatch 新增一份额度（**追加**，不覆盖已有的任何一份）
//
// 这是「再送一点」的正确入口：旧的批次原样保留（自己的剩余量、自己的到期日），
// 新批次独立成一行。旧批到期只让旧批失效，新批不受影响。
//
// 与改造前的 Save 的区别（关键）：
//
//	改造前 Save：INSERT ... ON DUPLICATE KEY UPDATE → 同 user_id 覆盖，
//	             旧的剩余量丢失、到期时间被重算。
//	现在 AddBatch：纯 INSERT，永远新增一行，绝不碰旧行。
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
	_, _, err := s.DB.Exec(
		`INSERT INTO user_extra_grant_batches
			(user_id, tier_mask, token_limit, token_used, deduct_mode, kind, expire_at, enabled, remark,
			 token_limit_hit, token_limit_miss, token_limit_out,
			 token_used_hit, token_used_miss, token_used_out)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		g.UserID, g.TierMask, mirrorLimit(g), g.TokenUsed, int(g.DeductMode),
		NormalizeGrantKind(g.Kind), expire, enabled,
		truncate(g.Remark, 200),
		g.TokenLimitHit, g.TokenLimitMiss, g.TokenLimitOut,
		g.TokenUsedHit, g.TokenUsedMiss, g.TokenUsedOut)
	if err != nil {
		return err
	}
	s.Invalidate(g.UserID)
	return nil
}

// mirrorLimit 落库时 token_limit 该写的值
//
// ## 落库约定（分项包）
//
//	分项包 → token_limit = 三项之和（镜像）
//	历史包 → token_limit 原样（三项全 0，口径不变）
//
// 为什么必须写镜像：单列 TokenLimit 有 20+ 处只读调用点（展示、封顶、
// 门禁）。若分项包把 token_limit 留成默认 0，那些调用点会读到 0，
// 而在旧口径里 0 意味着「不限量」——一份有上限的包会被显示成无限额度。
//
// 为什么镜像放在写入口强制而不是让调用方各自填：调用方有发货、管理员
// 发放、迁移三处，任何一处漏填都是一次静默的额度误判。写入口收口后，
// 调用方只需要填分项三项。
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
