// API 权限暂停（2026-12-09）。
//
// 内容安全命中后不再把 users.enabled 置 0（那会连登录一起封掉，用户看不到
// 原因也无法申诉），改为在 api_bans 里记一条「暂停 API 权限」：
//
//   - /v1 鉴权拒绝（见 httpsrv/server_part2.go 的 v1Auth）
//   - key_create 拒绝（见 httpsrv/userapi_part5.go）
//   - 登录、用户中心、工单都不受影响
//
// 解除由管理员在工单详情里操作（APIBanLift）。
package app

import "log"

// APIBan 一条 API 权限暂停记录
type APIBan struct {
	UserID        int
	Reason        string
	Detail        string
	ModerationRef string
	CreatedAt     string
}

// APIBanOf 查用户当前生效的 API 暂停（没有返回 nil）
func (a *App) APIBanOf(userID int) *APIBan {
	if a == nil || a.DB == nil || userID <= 0 {
		return nil
	}
	row, err := a.DB.QueryRow(
		`SELECT user_id, reason, detail, moderation_ref, created_at
		   FROM api_bans WHERE user_id = ? AND lifted_at IS NULL LIMIT 1`, userID)
	if err != nil || row == nil {
		return nil
	}
	return &APIBan{
		UserID:        intOf(row, "user_id"),
		Reason:        strOf(row, "reason"),
		Detail:        strOf(row, "detail"),
		ModerationRef: strOf(row, "moderation_ref"),
		CreatedAt:     strOf(row, "created_at"),
	}
}

// APIBanActive 用户当前是否处于 API 暂停状态（退款判定等场景用）
func (a *App) APIBanActive(userID int) bool {
	return a.APIBanOf(userID) != nil
}

// APIBanApply 暂停某用户的 API 权限（幂等；已暂停则更新原因与关联请求）
//
// 返回 true 表示「这次写入成功」。与旧的 ModerationBanUser 不同，这里
// **不改 users.enabled**，因此用户仍可登录、看通知、提交工单。
func (a *App) APIBanApply(userID int, reason, detail, ref string) bool {
	if a == nil || a.DB == nil || userID <= 0 {
		return false
	}
	now := a.Now().Format("2006-01-02 15:04:05")
	_, _, err := a.DB.Exec(
		`INSERT INTO api_bans (user_id, reason, detail, moderation_ref, created_at, lifted_at, lifted_by)
		 VALUES (?,?,?,?,?,NULL,'')
		 ON DUPLICATE KEY UPDATE
		   reason = VALUES(reason), detail = VALUES(detail),
		   moderation_ref = VALUES(moderation_ref),
		   created_at = VALUES(created_at), lifted_at = NULL, lifted_by = ''`,
		userID, reason, detail, ref, now)
	if err != nil {
		log.Printf("[apiban] 暂停用户 %d 的 API 权限失败: %v", userID, err)
		return false
	}
	// 鉴权缓存里可能还留着旧的 user 行（api_banned=0），必须立即失效。
	a.CacheClear("keys")
	log.Printf("[apiban] 已暂停用户 %d 的 API 权限：%s", userID, reason)
	return true
}

// APIBanLift 解除 API 暂停（管理员在工单里操作）
func (a *App) APIBanLift(userID int, by string) bool {
	if a == nil || a.DB == nil || userID <= 0 {
		return false
	}
	now := a.Now().Format("2006-01-02 15:04:05")
	affected, _, err := a.DB.Exec(
		"UPDATE api_bans SET lifted_at = ?, lifted_by = ? WHERE user_id = ? AND lifted_at IS NULL",
		now, by, userID)
	if err != nil {
		log.Printf("[apiban] 解除用户 %d 的 API 暂停失败: %v", userID, err)
		return false
	}
	if affected > 0 {
		a.CacheClear("keys")
		log.Printf("[apiban] 已解除用户 %d 的 API 暂停（操作人 %s）", userID, by)
	}
	return affected > 0
}
