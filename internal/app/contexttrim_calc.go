// 上下文预算的「估算辅助 / 裁剪实现 / 文案」。
//
// 从 contexttrim.go 按职责拆出（该文件超过 200 行目标线）：
//   - 这里只放纯函数式的估算、裁剪与文案
//   - 决策主流程（放行/拒绝/裁剪三选）留在 contexttrim.go
//   - 「接受降智」开关与拒绝文案留在 contextaccept.go
package app

import (
	"fmt"
	"math"
)

// ctxCharsRatio 源级「字符/token」校准系数（NULL=按字符构成估算）
func ctxCharsRatio(src map[string]any) *float64 {
	v, ok := src["token_chars_ratio"]
	if !ok || v == nil {
		return nil
	}
	f := floatOf(src, "token_chars_ratio")
	if f > 0.5 && f < 20.0 {
		return &f
	}
	return nil
}

// promptCharsTotal 消息数组的字符总数（含 tool_calls，用作裁剪比例基准）
func promptCharsTotal(msgs []any) int {
	n := 0
	for _, m := range msgs {
		if mm, ok := m.(map[string]any); ok {
			n += messageChars(mm)
		}
	}
	return n
}

// estTokensSystem 估算 system 消息的 token（裁剪前必须确认 system 不超预算）
func estTokensSystem(msgs []any, ratio *float64) int {
	total := 0
	for _, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		if role, _ := mm["role"].(string); role == "system" {
			total += EstTokensMessage(mm, ratio)
		}
	}
	return total
}

// ctxTrimToBudget 按 token 预算裁剪消息
//
// 复用 TraeTrimMessages：把 token 预算换算成字符预算（chars × budget / est），
// 这样与当前请求自洽，不需要第二套算法。
func (a *App) ctxTrimToBudget(msgs []any, msgBudget, est int, ratio *float64, budget CtxBudget) ([]any, string, string) {
	totalChars := promptCharsTotal(msgs)
	sysTokens := estTokensSystem(msgs, ratio)

	// system 本身超预算：无法在不改变模型行为的前提下完成 → 明确报错
	if sysTokens > msgBudget {
		return nil, a.ctxRejectMessage(est, msgBudget, sysTokens), ""
	}
	allowedChars := 0
	if est > 0 {
		allowedChars = int(math.Floor(float64(totalChars) * float64(maxInt(0, msgBudget)) / float64(est)))
	}
	if allowedChars <= 0 {
		return nil, a.ctxRejectMessage(est, msgBudget, sysTokens), ""
	}
	out := TraeTrimMessages(msgs, allowedChars)
	if len(out) == 0 {
		return nil, a.ctxRejectMessage(est, msgBudget, sysTokens), ""
	}
	after := EstTokensMessages(out, ratio)
	windowTxt := "未知"
	if budget.Window != nil {
		windowTxt = itoa(*budget.Window)
	}
	note := fmt.Sprintf("context 预算：估算 %d → %d token（预算 %d，模式 %d，窗口 %s）",
		est, after, msgBudget, budget.Mode, windowTxt)
	return out, "", note
}

// ctxRejectMessage 无法安全裁剪时的错误文案
func (a *App) ctxRejectMessage(est, budget, sysTokens int) string {
	return fmt.Sprintf(
		"请求上下文估算约 %d token，超出该模型可用输入预算 %d token"+
			"（system 消息本身约 %d token，无法安全裁剪）。"+
			"请缩短对话历史、减少粘贴内容，或改用上下文窗口更大的模型。",
		est, budget, sysTokens)
}

// ctxWarnIfNeeded 超预算告警（透明模式下唯一动作）
//
// 只在超过 settings.context_guard_warn_tokens 时记一条。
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
		budgetTxt = itoa(*budget.Tokens)
	}
	return true, fmt.Sprintf("context 告警：估算 %d token 已超阈值 %d（预算 %s，模式 %d，未裁剪）",
		estTokens, warnAt, budgetTxt, mode)
}
