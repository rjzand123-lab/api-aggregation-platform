// 本文件由 store.go 按职责拆分而来（原文件超 200 行硬上限）。
package usergrant

import (
	"strings"
	"time"
)

// Save 保存（插入或更新）某用户的额外额度
//
// 用 INSERT ... ON DUPLICATE KEY UPDATE 而不是「先查再决定 insert/update」：
// 后者在并发保存时可能写出两行（user_id 上有唯一键，第二行会失败但错误被吞）。
func (s *Store) Save(g *Grant) error {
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
		`INSERT INTO user_extra_grants
			(user_id, tier_mask, token_limit, token_used, deduct_mode, expire_at, enabled)
		 VALUES (?,?,?,?,?,?,?)
		 ON DUPLICATE KEY UPDATE
			tier_mask = VALUES(tier_mask),
			token_limit = VALUES(token_limit),
			deduct_mode = VALUES(deduct_mode),
			expire_at = VALUES(expire_at),
			enabled = VALUES(enabled)`,
		g.UserID, g.TierMask, g.TokenLimit, g.TokenUsed, int(g.DeductMode), expire, enabled)
	if err != nil {
		return err
	}
	s.Invalidate(g.UserID)
	return nil
}

// Delete 删除某用户的额外额度（彻底收回）
func (s *Store) Delete(userID int) error {
	if s.DB == nil || userID <= 0 {
		return nil
	}
	if _, _, err := s.DB.Exec("DELETE FROM user_extra_grants WHERE user_id = ?", userID); err != nil {
		return err
	}
	s.Invalidate(userID)
	return nil
}

// ResetUsed 清零已用量（保留档位与总量，等于「重新给满额度」）
func (s *Store) ResetUsed(userID int) error {
	if s.DB == nil || userID <= 0 {
		return nil
	}
	if _, _, err := s.DB.Exec("UPDATE user_extra_grants SET token_used = 0 WHERE user_id = ?", userID); err != nil {
		return err
	}
	s.Invalidate(userID)
	return nil
}

// AddUsed 累加已用 token（原子自增，不读改写）
//
// 用 `token_used = token_used + ?` 而不是「读出来加完写回去」：
// 后者在并发请求下会丢失增量，实测表现为「明明调了很多次，额度几乎没减」。
func (s *Store) AddUsed(userID int, tokens int64) error {
	if s.DB == nil || userID <= 0 || tokens <= 0 {
		return nil
	}
	if _, _, err := s.DB.Exec(
		"UPDATE user_extra_grants SET token_used = token_used + ? WHERE user_id = ?",
		tokens, userID); err != nil {
		return err
	}
	s.Invalidate(userID)
	return nil
}

// Expired 该额度是否已过期（expire_at 为空 = 永不过期）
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

// SetUsed 直接设置已用量（人工校正）
//
// 与 AddUsed 的区别：那个是累加（正常消耗路径），这个是覆盖（人工校正）。
// Save 刻意不覆盖 token_used（否则管理员改一下扣费模式就会把已用量清零、
// 白送一整份额度），因此「手动把额度改成已用尽/恢复满额」走这个独立入口。
func (s *Store) SetUsed(userID int, used int64) error {
	if s.DB == nil || userID <= 0 {
		return nil
	}
	if used < 0 {
		used = 0
	}
	if _, _, err := s.DB.Exec(
		"UPDATE user_extra_grants SET token_used = ? WHERE user_id = ?", used, userID); err != nil {
		return err
	}
	s.Invalidate(userID)
	return nil
}
