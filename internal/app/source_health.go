// 渠道检查：把「源级冷却 + 每个账号的冷却原因/剩余时间」收敛成一个只读诊断结果。
//
// 为什么需要它（2026-12-04）：
//
//	路由层已经按账号冷却、全账号不可用时锁源，但管理员在后台只能看到
//	「这个源被冷却了」这一条结论，看不到「是哪把 key、什么原因、还要等多久」。
//	排查时只能翻 request_logs 或 Redis，容易把「单账号限流」误判成「整源故障」。
//
// 本文件只做只读聚合，不写库、不清冷却：
//   - 源级：cooldown_until / cooldown_reason / quota_exhausted_until
//   - 账号级：kcd（限流/凭据）、qcd（额度）、credit（积分/签到）
//   - 汇总：可用账号数、是否全账号不可用、最早恢复剩余秒数
//
// 与转发链路口径一致：状态判断复用 keyRecoveryRemaining / sourceEarliestRecovery，
// 不另造一套「健康度」算法。
package app

// SourceHealth 渠道检查结果
//
// 返回 (data, true)；源不存在或无法查询时返回 (nil, false)。
func (a *App) SourceHealth(sourceID int) (map[string]any, bool) {
	if a == nil || a.DB == nil || sourceID <= 0 {
		return nil, false
	}
	src := a.SourceByID(sourceID)
	if src == nil {
		return nil, false
	}
	rows, err := a.DB.Query(
		"SELECT * FROM source_keys WHERE source_id = ? ORDER BY id ASC", sourceID)
	if err != nil {
		rows = nil
	}

	lastErrors := a.sourceLastErrors(sourceID)
	keys := make([]map[string]any, 0, len(rows))
	available := 0
	enabledTotal := 0
	for _, sk := range rows {
		if intOf(sk, "enabled") == 1 {
			enabledTotal++
		}
		item := a.sourceKeyHealth(src, sk, lastErrors[intOf(sk, "id")])
		if item["state"] == "available" {
			available++
		}
		keys = append(keys, item)
	}

	total := len(keys)
	allUnavailable := false
	earliest := 0
	if total > 0 {
		if sec, all := a.sourceEarliestRecovery(src); all {
			allUnavailable = true
			earliest = sec
		}
	}

	cooldownRemaining := 0
	if a.SourceCooldownActive(sourceID) {
		cooldownRemaining = a.SourceCooldownRemaining(sourceID)
		if cooldownRemaining <= 0 {
			cooldownRemaining = 1
		}
	}

	state := "ok"
	reason := strOf(src, "cooldown_reason")
	switch {
	case intOf(src, "status") != 1:
		state = "disabled"
		reason = "源已停用"
	case cooldownRemaining > 0:
		state = "cooldown"
	case enabledTotal == 0:
		state = "all_unavailable"
		reason = "源内没有启用的账号"
	case allUnavailable:
		state = "all_unavailable"
		if reason == "" {
			reason = "源内所有账号当前不可用"
		}
	}

	return map[string]any{
		"id":       sourceID,
		"name":     strOf(src, "name"),
		"protocol": strOf(src, "protocol"),
		"status":   intOf(src, "status"),
		"cooldown": map[string]any{
			"active":    cooldownRemaining > 0,
			"until":     strOf(src, "cooldown_until"),
			"reason":    strOf(src, "cooldown_reason"),
			"remaining": cooldownRemaining,
		},
		"quota_exhausted_until": strOf(src, "quota_exhausted_until"),
		"summary": map[string]any{
			"state":             state,
			"reason":            reason,
			"total":             total,
			"enabled_total":     enabledTotal,
			"available":         available,
			"unavailable":       total - available,
			"all_unavailable":   allUnavailable,
			"earliest_recovery": earliest,
		},
		"keys": keys,
	}, true
}
