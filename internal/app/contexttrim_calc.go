// 上下文估算辅助已随「提前裁剪」下线（2026-12-15）：不再预估会不会超，
// 改为上游真报超限时当场裁一次并重试（见 ctxtrim_retry.go / ctxcap.go）。
// 保留 ctxWarnIfNeeded 供诊断路径调用（只记告警，不参与放行判定）。
package app

// ctxWarnIfNeeded 超预算告警（只记一条，不影响放行）
func (a *App) ctxWarnIfNeeded(estTokens int, budget CtxBudget, mode int) (bool, string) {
	warnAt := a.SettingInt("context_guard_warn_tokens", 200000)
	if warnAt < 1 {
		warnAt = 1
	}
	if estTokens < warnAt {
		return false, ""
	}
	budgetTxt := "未知"
	if budget.Tokens != nil {
		budgetTxt = Itoa(*budget.Tokens)
	}
	return true, "context 告警：估算 " + Itoa(estTokens) + " token 已超阈值 " + Itoa(warnAt) +
		"（预算 " + budgetTxt + "，模式 " + Itoa(mode) + "，未裁剪）"
}