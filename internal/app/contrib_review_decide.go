// 贡献审核的「决策与落库」：通过（自动建源 + 绑密钥）/ 拒绝 / 失败留痕。
//
// 从 contrib_review.go 拆出（该文件 237 行，已近 240 死线）。拆分依据：
// 原文件同时承担「只读列表查询（列表/用户自查）」与「审核决策（解密密钥、建源、写密钥）」——
// 后者是本模块唯一的写路径与唯一解密点，审查关注点（权限、幂等、审计）与列表完全不同。
package app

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
			"贡献源 "+Itoa(userID), baseURL, proto)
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
