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
	sql += " ORDER BY s.id DESC LIMIT " + itoaSafe(limit)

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

// ApproveContribution 审核通过：解密密钥 → 建源（若需）→ 写密钥 → 建归属
//
// 返回 (新建的 source_key_id, 错误文案)。
//
// 幂等保护：只有 status=0（待审）才能通过。重复点「通过」不会重复建源——
// 第二次会因 status 已不是 0 而被拒绝，这是「千万不要出问题」的要求。
//
// 失败处理：任何一步失败都**不**把状态改成已通过，保持待审，
// 让管理员可以重试；同时把失败原因写进 review_note 便于排查。
func (a *App) ApproveContribution(submissionID int, operator, note string) (int, string) {
	if submissionID <= 0 {
		return 0, "参数错误"
	}
	row, err := a.DB.QueryRow(
		`SELECT user_id, base_url, protocol, key_value_enc, upstream_kind, reward_plan, status, match_source_id
		 FROM contrib_submissions WHERE id = ? LIMIT 1`, submissionID)
	if err != nil || row == nil {
		return 0, "申请不存在"
	}
	// 幂等：已审过的不再处理
	if st := intOf(row, "status"); st != ContribPending {
		return 0, "该申请已审核过（当前状态 " + contribStatusName(st) + "）"
	}
	// 二次校验上游类型：提交后管理员可能改过策略，且这是硬性拒绝项
	if !UpstreamKindAccepted(strOf(row, "upstream_kind")) {
		return 0, "上游类型不是免费/限量渠道，不可通过"
	}

	plain := a.KeyDecrypt(strOf(row, "key_value_enc"))
	if plain == "" {
		return 0, "密钥解密失败（密钥可能已轮换）"
	}

	userID := intOf(row, "user_id")
	baseURL := strOf(row, "base_url")
	proto := strOf(row, "protocol")
	rewardPlan := intOf(row, "reward_plan")

	// 决定落到哪个源：提交时匹配到的（可能已被删）或按地址再匹配一次
	sourceID := intOf(row, "match_source_id")
	if sourceID <= 0 {
		sourceID = a.matchSourceByURL(baseURL)
	}
	if sourceID <= 0 {
		// 仍不存在：自动建一条全局源
		//
		// tier 默认 0（初级档）：具体档位应由管理员在渠道页调整，
		// 这里不猜测——猜高了会让贡献者的源被当成高级档资源白送出去。
		// status=1 启用，priority 取默认 100。
		_, lastID, err := a.DB.Exec(
			`INSERT INTO api_sources (user_id, name, base_url, protocol, tier, priority, status)
			 VALUES (NULL, ?, ?, ?, 0, 100, 1)`,
			"贡献源 "+itoaSafe(userID), baseURL, proto)
		if err != nil {
			a.markReviewFailed(submissionID, operator, "自动建源失败")
			return 0, "自动建源失败"
		}
		sourceID = int(lastID)
		// 新源必须重建 abilities 索引，否则选源时看不到它的模型
		a.AbilitiesRebuild(sourceID)
	}

	keyID, errMsg := a.bindContributionKey(sourceID, userID, plain, rewardPlan)
	if errMsg != "" {
		a.markReviewFailed(submissionID, operator, errMsg)
		return 0, errMsg
	}

	// 全部成功才落审核状态
	_, _, err = a.DB.Exec(
		`UPDATE contrib_submissions
		 SET status = ?, review_note = ?, reviewed_by = ?, reviewed_at = NOW(), match_source_id = ?
		 WHERE id = ? AND status = ?`,
		ContribApproved, note, operator, sourceID, submissionID, ContribPending)
	if err != nil {
		return keyID, "密钥已绑定但审核状态写入失败，请手工核对"
	}
	return keyID, ""
}

// RejectContribution 审核拒绝
//
// 只改状态，不删行：保留记录便于用户申诉与运营复盘。
func (a *App) RejectContribution(submissionID int, operator, reason string) string {
	if submissionID <= 0 {
		return "参数错误"
	}
	if reason == "" {
		reason = "不符合接受条件"
	}
	// 返回顺序是 (affected, lastInsertID, err)，affected 在前。
	// 原写作 `_, affected` 取到的是 lastInsertID（UPDATE 恒为 0），
	// 于是「审核成功」也被判成「该申请已审核过或不存在」。
	affected, _, err := a.DB.Exec(
		`UPDATE contrib_submissions SET status = ?, review_note = ?, reviewed_by = ?, reviewed_at = NOW()
		 WHERE id = ? AND status = ?`,
		ContribRejected, reason, operator, submissionID, ContribPending)
	if err != nil {
		return "操作失败"
	}
	if affected == 0 {
		return "该申请已审核过或不存在"
	}
	return ""
}

// markReviewFailed 记录审核过程中的失败原因（状态仍保持待审）
func (a *App) markReviewFailed(submissionID int, operator, msg string) {
	_, _, _ = a.DB.Exec(
		"UPDATE contrib_submissions SET review_note = ?, reviewed_by = ? WHERE id = ?",
		"审核未完成："+msg, operator, submissionID)
}

// contribStatusName 状态名（错误文案用）
func contribStatusName(st int) string {
	switch st {
	case ContribPending:
		return "待审核"
	case ContribApproved:
		return "已通过"
	case ContribRejected:
		return "已拒绝"
	}
	return "未知"
}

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
