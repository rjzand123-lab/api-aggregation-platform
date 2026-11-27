// 贡献自动审核：实测通过即自动通过并绑定（2026-11-27）。
//
// 需求原话：「他自己新增渠道之后，如果说自动程序审核通过……之后，
// 自动绑定上去能做到吗？」——能做到，本文件就是这条路径。
//
// ## 为什么可以自动通过
//
// 「能不能用」是一个**可客观验证**的事实：拿用户提交的密钥，对上游真发
// 一次最小请求，跑通就是能用。这与「值不值得收」不同——后者要判断上游
// 质量、是否免费渠道、是否会被风控封号，只能人工。
//
// 因此自动审核只负责「可用性」这一票，并且**只在材料齐备时**才投：
//
//	① 已有源（base_url 匹配到）→ 该源已有模型清单 → 可实测 → 自动通过
//	② 全新源 → 该源还没有模型清单，无从实测 → 转人工
//	   （管理员导入模型后才能测，见 adminContribApprove）
//
// 这条边界与 SubmitContribution 里「已有源先实测再绑定」的逻辑一致：
// 能测就测、测过就用，测不了的交给人。
//
// ## 与人工审核的关系
//
// 自动通过**不绕过**任何校验：上游类型、SSRF 白名单、重复提交、归属唯一性
// 全部走 ApproveContribution 同一套代码（见 TryAutoApprove 末尾的委托）。
// 也就是说自动审核只是「替管理员点了那个通过按钮」，判定条件完全一致。
//
// 管理员仍可在审核页撤销（贡献记录会显示为「已通过 / 自动」，
// 可手工解绑，见 admin-user-binding.go）。
package app

// AutoApproveResult 自动审核结果
type AutoApproveResult struct {
	// Approved 是否已自动通过并绑定
	Approved bool
	// SourceID / SourceKeyID 通过后的 id
	SourceID    int
	SourceKeyID int
	// Reason 未通过的原因（展示给用户，说明为什么转人工）
	Reason string
}

// TryAutoApprove 尝试自动审核一条待审申请
//
// 调用点：SubmitContribution 写入待审记录之后。
//
// 返回值 Approved=false 时**不改任何状态**，记录保持待审等管理员处理，
// 并把 Reason 作为 review_note 展示（用户与管理员都能看到「为什么没自动过」）。
//
// 失败一律转人工，绝不因为「测不出来」而拒绝用户——那会把「上游暂时抖动」
// 变成「用户的贡献被驳回」。
func (a *App) TryAutoApprove(submissionID int) AutoApproveResult {
	if submissionID <= 0 {
		return AutoApproveResult{Reason: "参数错误"}
	}
	row, err := a.DB.QueryRow(
		`SELECT user_id, base_url, protocol, key_value_enc, upstream_kind, status, match_source_id
		 FROM contrib_submissions WHERE id = ? LIMIT 1`, submissionID)
	if err != nil || row == nil {
		return AutoApproveResult{Reason: "申请不存在"}
	}
	if intOf(row, "status") != ContribPending {
		return AutoApproveResult{Reason: "该申请不是待审状态"}
	}
	// 上游类型不合法 → 不自动通过（也不驳回，交人工说明原因）
	if !UpstreamKindAccepted(strOf(row, "upstream_kind")) {
		return AutoApproveResult{Reason: "上游类型需人工确认"}
	}

	// 只有能匹配到已有源才可能自动通过：全新源没有模型清单，无从实测。
	sourceID := intOf(row, "match_source_id")
	if sourceID <= 0 {
		sourceID = a.matchSourceByURL(strOf(row, "base_url"))
	}
	if sourceID <= 0 {
		return AutoApproveResult{Reason: "全新上游需管理员导入模型后人工审核"}
	}

	// 实测：密钥 + 该源已勾选的模型，真发一次最小请求
	plain := a.KeyDecrypt(strOf(row, "key_value_enc"))
	if plain == "" {
		return AutoApproveResult{Reason: "密钥解密失败，需人工核对"}
	}
	if msg := a.VerifyContributionSource(sourceID, plain); msg != "" {
		return AutoApproveResult{Reason: msg}
	}

	// 实测通过 → 走与人工审核**完全相同**的那条路径
	// （不另写一份绑定逻辑，避免两套规则漂移）
	keyID, errMsg := a.ApproveContribution(submissionID, "system", "自动审核：实测通过")
	if errMsg != "" {
		return AutoApproveResult{Reason: "自动绑定失败：" + errMsg}
	}
	return AutoApproveResult{Approved: true, SourceID: sourceID, SourceKeyID: keyID}
}
