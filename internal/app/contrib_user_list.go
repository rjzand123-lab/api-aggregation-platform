// 用户端「我的贡献」列表（只读，只按 user_id 过滤）。
//
// 从 contrib_review.go 拆出（该文件 237 行）。拆分依据：与管理员列表分文件——
// 两者过滤条件不同（管理员看全部、用户只看自己），混在一个函数里最容易漏掉过滤条件造成越权。
package app

// UserContribSubmissions 某用户自己的贡献记录（只含掩码，**无密钥**）
//
// 用户端「我的贡献」列表用。与 ListContribSubmissions 分开是因为：
// 前者带用户名（管理端看），后者只按 user_id 过滤（用户只看自己的），
// 混用一个函数容易漏掉过滤条件造成越权。
func (a *App) UserContribSubmissions(userID int) []map[string]any {
	if userID <= 0 {
		return nil
	}
	rows, err := a.DB.Query(
		`SELECT id, base_url, protocol, key_mask, status, review_note,
		        DATE_FORMAT(created_at, '%Y-%m-%d %H:%i') AS created_at
		 FROM contrib_submissions WHERE user_id = ? ORDER BY id DESC LIMIT 100`, userID)
	if err != nil {
		return nil
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		st := intOf(r, "status")
		out = append(out, map[string]any{
			"id":          intOf(r, "id"),
			"base_url":    strOf(r, "base_url"),
			"protocol":    strOf(r, "protocol"),
			"key_mask":    strOf(r, "key_mask"),
			"status":      st,
			"status_name": contribStatusName(st),
			"review_note": strOf(r, "review_note"),
			"created_at":  strOf(r, "created_at"),
		})
	}
	return out
}
