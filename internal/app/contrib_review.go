// 贡献审核：管理员审核待审申请，通过后自动建源/绑密钥（2026-11-27）。
//
// 需求：「像那一种后台没有的源，他如果添加进去了，我们这边首先一定不能
// 看到密钥，只有管理员的审核通过了之后，才会自动把密钥弄过去，
// 然后在后台新增一条上源。」
//
// 安全要点：
//   - 列表接口只返回掩码，不返回 key_value_enc 的明文（也不返回密文，
//     密文本身没有展示价值且增加泄露面）
//   - 审核通过时才解密，解密结果只写进 source_keys，不回显给任何界面
package app

// ContribSubmissionView 待审申请的展示视图（**不含密钥明文/密文**）
type ContribSubmissionView struct {
	ID            int
	UserID        int
	Username      string
	BaseURL       string
	Protocol      string
	KeyMask       string
	MatchSourceID int
	UpstreamKind  string
	RewardPlan    int
	Status        int
	ReviewNote    string
	ReviewedBy    string
	ReviewedAt    string
	CreatedAt     string
}

// ListContribSubmissions 列出申请（status < 0 表示全部）
//
// 只 SELECT 掩码列，**不查 key_value_enc**：即便调用方误用，
// 也不可能从这里拿到密钥。
func (a *App) ListContribSubmissions(status int, limit int) []ContribSubmissionView {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	sql := `SELECT s.id, s.user_id, COALESCE(u.username, '') AS username,
	               s.base_url, s.protocol, s.key_mask, s.match_source_id,
	               s.upstream_kind, s.reward_plan, s.status,
	               s.review_note, s.reviewed_by,
	               COALESCE(DATE_FORMAT(s.reviewed_at, '%Y-%m-%d %H:%i'), '') AS reviewed_at,
	               DATE_FORMAT(s.created_at, '%Y-%m-%d %H:%i') AS created_at
	        FROM contrib_submissions s
	        LEFT JOIN users u ON u.id = s.user_id`
	args := []any{}
	if status >= 0 {
		sql += " WHERE s.status = ?"
		args = append(args, status)
	}
	sql += " ORDER BY s.id DESC LIMIT " + Itoa(limit)

	rows, err := a.DB.Query(sql, args...)
	if err != nil {
		return nil
	}
	out := make([]ContribSubmissionView, 0, len(rows))
	for _, r := range rows {
		out = append(out, ContribSubmissionView{
			ID:            intOf(r, "id"),
			UserID:        intOf(r, "user_id"),
			Username:      strOf(r, "username"),
			BaseURL:       strOf(r, "base_url"),
			Protocol:      strOf(r, "protocol"),
			KeyMask:       strOf(r, "key_mask"),
			MatchSourceID: intOf(r, "match_source_id"),
			UpstreamKind:  strOf(r, "upstream_kind"),
			RewardPlan:    intOf(r, "reward_plan"),
			Status:        intOf(r, "status"),
			ReviewNote:    strOf(r, "review_note"),
			ReviewedBy:    strOf(r, "reviewed_by"),
			ReviewedAt:    strOf(r, "reviewed_at"),
			CreatedAt:     strOf(r, "created_at"),
		})
	}
	return out
}
