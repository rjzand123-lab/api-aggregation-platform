// 工单系统（2026-12-09）。
//
// ## 为什么需要
//
// 内容安全命中现在只暂停 API 权限、不封账号。用户被暂停后需要一个**可追踪**
// 的申诉入口；管理员也需要从工单直接跳到「当时到底发了什么请求」。
//
// 数据结构：
//
//	tickets          主单（用户、主题、状态、关联的违规请求体路径）
//	ticket_messages  往来消息（is_admin 区分谁说的）
//
// 状态机：open（待处理）→ processing（处理中）→ closed（已关闭）。
// 管理员回复会把 closed 重新拉回 processing；用户回复会把 closed 拉回 open。
package app

import (
	"strings"
)

// 工单状态
const (
	TicketOpen       = "open"
	TicketProcessing = "processing"
	TicketClosed     = "closed"
)

// 工单分类
const (
	TicketCategoryAppeal = "appeal"
	TicketCategoryOther  = "other"
)

// TicketCreate 新建工单（首条消息与主单一起写入）
//
// userID/username 来自会话，不信任请求体；ref 是被暂停时关联的违规请求体路径，
// 由服务端在创建时回填（用户不传）。
func (a *App) TicketCreate(userID int, username, subject, category, content, ref string) (int, string) {
	if a == nil || a.DB == nil || userID <= 0 {
		return 0, "未登录"
	}
	subject = strings.TrimSpace(subject)
	content = strings.TrimSpace(content)
	if subject == "" || len([]rune(subject)) > 200 {
		return 0, "主题不能为空，且不超过 200 字"
	}
	if content == "" || len([]rune(content)) > 4000 {
		return 0, "内容不能为空，且不超过 4000 字"
	}
	if category != TicketCategoryOther {
		category = TicketCategoryAppeal
	}
	now := a.Now().Format("2006-01-02 15:04:05")
	_, lastID, err := a.DB.Exec(
		`INSERT INTO tickets (user_id, subject, category, status, moderation_ref, created_at, updated_at)
		 VALUES (?,?,?,?,?,?,?)`,
		userID, subject, category, TicketOpen, ref, now, now)
	if err != nil {
		return 0, "提交失败，请稍后重试"
	}
	tid := int(lastID)
	if _, _, err := a.DB.Exec(
		`INSERT INTO ticket_messages (ticket_id, author_id, author_name, is_admin, content, created_at)
		 VALUES (?,?,?,0,?,?)`, tid, userID, username, content, now); err != nil {
		// 首条消息写失败就把主单删掉，避免留下一个空工单
		a.DB.Exec("DELETE FROM tickets WHERE id = ?", tid)
		return 0, "提交失败，请稍后重试"
	}
	return tid, ""
}

// TicketListByUser 用户自己的工单
func (a *App) TicketListByUser(userID, limit int) []map[string]any {
	out := []map[string]any{}
	if a == nil || a.DB == nil || userID <= 0 {
		return out
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := a.DB.Query(
		`SELECT id, subject, category, status, moderation_ref, created_at, updated_at
		   FROM tickets WHERE user_id = ? ORDER BY id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return out
	}
	for _, r := range rows {
		out = append(out, ticketRow(r))
	}
	return out
}

// TicketListAll 管理员视角的全部工单（可按状态过滤）
func (a *App) TicketListAll(status string, limit int) []map[string]any {
	out := []map[string]any{}
	if a == nil || a.DB == nil {
		return out
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q := `SELECT t.id, t.user_id, t.subject, t.category, t.status, t.moderation_ref,
		         t.created_at, t.updated_at, u.username
		    FROM tickets t LEFT JOIN users u ON u.id = t.user_id`
	args := []any{}
	if status == TicketOpen || status == TicketProcessing || status == TicketClosed {
		q += " WHERE t.status = ?"
		args = append(args, status)
	}
	q += " ORDER BY t.id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := a.DB.Query(q, args...)
	if err != nil {
		return out
	}
	for _, r := range rows {
		m := ticketRow(r)
		m["user_id"] = intOf(r, "user_id")
		m["username"] = strOf(r, "username")
		out = append(out, m)
	}
	return out
}

func ticketRow(r map[string]any) map[string]any {
	return map[string]any{
		"id":             intOf(r, "id"),
		"subject":        strOf(r, "subject"),
		"category":       strOf(r, "category"),
		"status":         strOf(r, "status"),
		"moderation_ref": strOf(r, "moderation_ref"),
		"created_at":     strOf(r, "created_at"),
		"updated_at":     strOf(r, "updated_at"),
	}
}

// TicketGet 读一张工单 + 全部消息
//
// userID > 0 时强制归属校验（用户端）；userID == 0 表示管理员（不校验归属）。
func (a *App) TicketGet(id, userID int) (map[string]any, []map[string]any, bool) {
	if a == nil || a.DB == nil || id <= 0 {
		return nil, nil, false
	}
	q := `SELECT t.id, t.user_id, t.subject, t.category, t.status, t.moderation_ref,
	             t.created_at, t.updated_at, u.username
	        FROM tickets t LEFT JOIN users u ON u.id = t.user_id WHERE t.id = ?`
	args := []any{id}
	if userID > 0 {
		q += " AND t.user_id = ?"
		args = append(args, userID)
	}
	row, err := a.DB.QueryRow(q, args...)
	if err != nil || row == nil {
		return nil, nil, false
	}
	t := ticketRow(row)
	t["user_id"] = intOf(row, "user_id")
	t["username"] = strOf(row, "username")

	msgs := []map[string]any{}
	rows, err := a.DB.Query(
		`SELECT id, author_id, author_name, is_admin, content, created_at
		   FROM ticket_messages WHERE ticket_id = ? ORDER BY id ASC`, id)
	if err == nil {
		for _, m := range rows {
			msgs = append(msgs, map[string]any{
				"id":          intOf(m, "id"),
				"author_id":   intOf(m, "author_id"),
				"author_name": strOf(m, "author_name"),
				"is_admin":    intOf(m, "is_admin") == 1,
				"content":     strOf(m, "content"),
				"created_at":  strOf(m, "created_at"),
			})
		}
	}
	return t, msgs, true
}

// TicketReply 追加一条消息
//
// 返回 (是否成功, 错误文案)。用户端会先校验工单归属；管理员不校验。
func (a *App) TicketReply(id, authorID int, authorName string, isAdmin bool, content string) (bool, string) {
	content = strings.TrimSpace(content)
	if content == "" || len([]rune(content)) > 4000 {
		return false, "回复不能为空，且不超过 4000 字"
	}
	if a == nil || a.DB == nil || id <= 0 {
		return false, "工单不存在"
	}
	t, _, ok := a.TicketGet(id, func() int {
		if isAdmin {
			return 0
		}
		return authorID
	}())
	if !ok || t == nil {
		return false, "工单不存在或无权操作"
	}
	now := a.Now().Format("2006-01-02 15:04:05")
	isAdminInt := 0
	if isAdmin {
		isAdminInt = 1
	}
	if _, _, err := a.DB.Exec(
		`INSERT INTO ticket_messages (ticket_id, author_id, author_name, is_admin, content, created_at)
		 VALUES (?,?,?,?,?,?)`, id, authorID, authorName, isAdminInt, content, now); err != nil {
		return false, "回复失败，请稍后重试"
	}
	// 管理员回复 → 进入处理中；用户回复 → 只有已关闭时重新打开。
	// 不能写成「只有 closed 才改」：open 状态下管理员第一次回复也应变成 processing。
	if isAdmin {
		a.DB.Exec("UPDATE tickets SET updated_at = ?, status = ? WHERE id = ?",
			now, TicketProcessing, id)
	} else {
		a.DB.Exec(
			`UPDATE tickets SET updated_at = ?,
			        status = IF(status = ?, ?, status) WHERE id = ?`,
			now, TicketClosed, TicketOpen, id)
	}
	return true, ""
}

// TicketClose 关闭工单
func (a *App) TicketClose(id int) bool {
	if a == nil || a.DB == nil || id <= 0 {
		return false
	}
	now := a.Now().Format("2006-01-02 15:04:05")
	affected, _, err := a.DB.Exec(
		"UPDATE tickets SET status = ?, updated_at = ? WHERE id = ?", TicketClosed, now, id)
	return err == nil && affected > 0
}
