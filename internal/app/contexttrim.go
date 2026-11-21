// 上下文预算的执行层：按 token 预算裁剪消息 / 超限告警 / 无法裁剪时明确拒绝。
//
// 设计原则（与 PHP common/context-trim.php 一致）：
//   - 复用 TraeTrimMessages 的「轮次分组 + 从新到旧累加 + system 必留」算法，
//     只把字符预算换算成与当前请求自洽的字符数（chars × budget / est），
//     因此不需要第二套裁剪算法
//   - system 本身就超预算 → 明确 400，绝不伪装成功、也绝不发出去让上游静默截断
//   - 透明模式只算、只记、只告警，请求照原样发出
package app

import (
	"fmt"
	"math"
	"strings"
)

// CtxApplyResult 上下文处理结果
type CtxApplyResult struct {
	Body           map[string]any
	TrimApplied    bool
	TrimmedCount   int
	Warned         bool
	Note           string
	// Reject 非空表示应拒绝该请求（400 context_budget_exceeded）
	Reject string
}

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

// CtxApply 应用上下文预算（在 PrepareUpstreamRequest 之后、发上游之前调用一次）
//
// 返回处理后的请求体（未裁剪时与原入参逐键相同）。
func (a *App) CtxApply(body map[string]any, src map[string]any, model string) CtxApplyResult {
	res := CtxApplyResult{Body: body}

	msgs, ok := body["messages"].([]any)
	if !ok || len(msgs) == 0 {
		return res
	}

	mode := a.CtxModeResolve(src, model)
	ratio := ctxCharsRatio(src)
	est := EstTokensMessages(msgs, ratio)
	toolsTokens := EstTokensTools(body["tools"])
	budget := a.CtxBudgetFor(src, model, body, mode)

	// 透明模式（也是默认）：只算、只记、只告警；请求照原样发出
	if mode == CtxTransparent {
		res.Warned, res.Note = a.ctxWarnIfNeeded(est+toolsTokens, budget, mode)
		return res
	}
	// 平衡/保护：窗口未知时绝不猜测，退回透明
	if budget.Tokens == nil {
		res.Warned, res.Note = a.ctxWarnIfNeeded(est+toolsTokens, budget, mode)
		return res
	}
	msgBudget := *budget.Tokens - toolsTokens
	if msgBudget < 0 {
		msgBudget = 0
	}
	if est <= msgBudget {
		return res // 预算内：一个字节都不改
	}

	// 需要裁剪
	out, reject, note := a.ctxTrimToBudget(msgs, msgBudget, est, ratio, budget)
	if reject != "" {
		res.Reject = reject
		return res
	}
	if out == nil {
		return res // 无法安全裁剪的极端情形已在内部拦住
	}
	nb := copyMap(body)
	nb["messages"] = out
	res.Body = nb
	res.TrimApplied = true
	res.TrimmedCount = len(msgs) - len(out)
	res.Note = note
	return res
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

// CtxApplyToBody 便捷封装：直接返回处理后的 body（拒绝时返回原 body 并由调用方检查）
func (a *App) CtxApplyToBody(body map[string]any, src map[string]any, model string) map[string]any {
	return a.CtxApply(body, src, model).Body
}

var _ = strings.TrimSpace
