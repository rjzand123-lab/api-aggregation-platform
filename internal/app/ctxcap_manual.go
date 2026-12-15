// 手动配置优先于自动学习：源上填的字符预算 / 换算系数有人工意图时以它为准。
//
// 优先级：源上的 context_budget_chars（>0 才生效）→ 自动学到的 max_ok_chars → 当前规模减半。
// 换算系数 token_chars_ratio 只用于「估算 token 告警」，不再参与裁剪判定。
package app

// ctxManualBudget 源上手动配置的字符预算（<=0 或未填 = 未配置）
func ctxManualBudget(src map[string]any) int {
	if src == nil {
		return 0
	}
	n := intOf(src, "context_budget_chars")
	if n <= 0 {
		return 0
	}
	return n
}

// ctxTrimBudgetForSrc 本次重试该裁到多少字符（手动优先，其次自动学习）
//
// 返回 0 表示「没有可用目标」——此时调用方不裁、原样重试也没意义，直接放弃。
func (a *App) ctxTrimBudgetForSrc(src map[string]any, sourceID int, model string, curChars int) int {
	if b := ctxManualBudget(src); b > 0 && b < curChars {
		return b
	}
	return a.ctxTrimBudgetFor(sourceID, model, curChars)
}