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
			(user_id, tier_mask, token_limit, token_used, deduct_mode, kind, expire_at, enabled, remark)
		 VALUES (?,?,?,?,?,?,?,?,?)`,
		g.UserID, g.TierMask, g.TokenLimit, g.TokenUsed, int(g.DeductMode),
		NormalizeGrantKind(g.Kind), expire, enabled,
		truncate(g.Remark, 200))
	if err != nil {
		return err
	}
	s.Invalidate(g.UserID)
	return nil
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
	if _, _, err := s.DB.Exec(
		`UPDATE user_extra_grant_batches
		 SET tier_mask = ?, token_limit = ?, deduct_mode = ?, kind = ?, expire_at = ?, enabled = ?, remark = ?
		 WHERE id = ?`,
		g.TierMask, g.TokenLimit, int(g.DeductMode), NormalizeGrantKind(g.Kind), expire, enabled,
		truncate(g.Remark, 200), g.ID); err != nil {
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

// ResetUsedBatch 清零**指定批次**的已用量（保留档位与总量 = 该批重新给满）
func (s *Store) ResetUsedBatch(userID, batchID int) error {
	if s.DB == nil || userID <= 0 || batchID <= 0 {
		return nil
	}
	if _, _, err := s.DB.Exec(
		"UPDATE user_extra_grant_batches SET token_used = 0 WHERE id = ? AND user_id = ?",
		batchID, userID); err != nil {
		return err
	}
	s.Invalidate(userID)
	return nil
}

// ResetUsedAll 清零某用户**全部有效批次**的已用量
func (s *Store) ResetUsedAll(userID int) error {
	if s.DB == nil || userID <= 0 {
		return nil
	}
	if _, _, err := s.DB.Exec(
		"UPDATE user_extra_grant_batches SET token_used = 0 WHERE user_id = ?", userID); err != nil {
		return err
	}
	s.Invalidate(userID)
	return nil
}

// AddUsed 累加已用 token —— **按 FIFO 扣到各批次**
//
// 这是改造的核心：不能简单地对「某一份」加，必须按「先到期的先扣」分配。
//
// 为什么必须 FIFO：假设 A 批（3 天后到期）剩 100 万、B 批（30 天后到期）剩 0。
// 如果扣到 B 上，A 到期时那 100 万原封不动作废 = 白送；
// 如果扣到 A 上，A 的余量被真实消耗，到期作废的只是没花掉的部分。
//
// 实现要点：
//   - 用 `token_used = token_used + ?` 原子自增，不读改写（并发会丢增量）
//   - 分配顺序取 Active(now) 的顺序（已按到期时间升序）
//   - 不限量批次（token_limit=0）也参与扣减：它的已用量要能统计，
//     否则「不限量」的用户永远显示已用 0，看不出消耗情况
//   - 全部批次都不限量时，扣到第一份即可（数值无上限意义，但要留痕）
func (s *Store) AddUsed(userID int, tokens int64) error {
	if s.DB == nil || userID <= 0 || tokens <= 0 {
		return nil
	}
	now := s.now()
	gs := s.GetSet(userID)
	act := gs.Active(now)
	if len(act) == 0 {
		return nil
	}

	left := tokens
	for _, g := range act {
		if left <= 0 {
			break
		}
		take := left
		if g.TokenLimit > 0 {
			// 有限量：最多扣到本批上限，剩余的量给下一批
			rem := g.TokenLimit - g.TokenUsed
			if rem <= 0 {
				continue
			}
			if take > rem {
				take = rem
			}
		}
		if _, _, err := s.DB.Exec(
			"UPDATE user_extra_grant_batches SET token_used = token_used + ? WHERE id = ?",
			take, g.ID); err != nil {
			return err
		}
		left -= take
	}
	// 全部批次都已满（理论上不该走到这，因为 Actiive 已滤掉用尽的）：
	// 剩下的量没有归属，直接丢弃 —— 额度用尽后的调用由下一次请求拦截，
	// 本次已经发出去了无法取消，多记也没地方记。
	s.Invalidate(userID)
	return nil
}

// SetUsedBatch 直接设置**指定批次**的已用量（人工校正）
func (s *Store) SetUsedBatch(userID, batchID int, used int64) error {
	if s.DB == nil || userID <= 0 || batchID <= 0 {
		return nil
	}
	if used < 0 {
		used = 0
	}
	if _, _, err := s.DB.Exec(
		"UPDATE user_extra_grant_batches SET token_used = ? WHERE id = ? AND user_id = ?",
		used, batchID, userID); err != nil {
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
