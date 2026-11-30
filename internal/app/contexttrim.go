// 上下文预算的执行层：按 token 预算裁剪消息 / 超限告警 / 无法裁剪时明确拒绝。
//
// 设计原则：
//   - 复用 TraeTrimMessages 的「轮次分组 + 从新到旧累加 + system 必留」算法，
//     只把字符预算换算成与当前请求自洽的字符数（chars × budget / est），
//     因此不需要第二套裁剪算法
//   - system 本身就超预算 → 明确 400，绝不伪装成功、也绝不发出去让上游静默截断
//   - **超限默认拒绝**（2026-11-28）：估算超预算直接 400 并给出怎么设置的
//     指引；只有显式开启「接受降智」才裁剪放行（与 context_guard_mode 无关）。
//     详见 contextaccept.go
//   - 预算未知（窗口未配置）时无从判断超限，只告警、原样放行
package app

import (
	"strings"
)

// 说明：估算辅助（ctxCharsRatio/estTokensSystem 等）、裁剪实现（ctxTrimToBudget）
// 与告警文案在 contexttrim_calc.go；「接受降智」开关与超限拒绝文案在 contextaccept.go。

// CtxApplyResult 上下文处理结果
type CtxApplyResult struct {
	Body         map[string]any
	TrimApplied  bool
	TrimmedCount int
	Warned       bool
	Note         string
	// Reject 非空表示应拒绝该请求（400 context_budget_exceeded）
	Reject string
}

// CtxApply 应用上下文预算（在 PrepareUpstreamRequest 之后、发上游之前调用一次）
//
// 返回处理后的请求体（未裁剪时与原入参逐键相同）。
// key 是该请求所用密钥的 client_keys 行（可为 nil），用于读取密钥级的
// trim_accept 覆盖全局口径；传 nil 时等同「跟随全局」。
func (a *App) CtxApply(body map[string]any, src map[string]any, model string, key map[string]any) CtxApplyResult {
	mode := a.CtxModeResolve(src, model)
	budget := a.CtxBudgetFor(src, model, body, mode)
	return a.ctxApplyWithBudget(body, src, mode, budget, key)
}

// CtxApplyWithBudget 同 CtxApply，但预算由调用方给定（测试与离线校验用）
//
// 抽出来的目的：预算计算要读 model_meta（DB），而「超限怎么处置」是纯策略。
// 分开之后策略可以被单测直接钉住，不必为了测拒绝/裁剪去造一套 DB 夹具。
func (a *App) CtxApplyWithBudget(body map[string]any, src map[string]any, model string, budget CtxBudget) CtxApplyResult {
	mode := a.CtxModeResolve(src, model)
	return a.ctxApplyWithBudget(body, src, mode, budget, nil)
}

// ctxApplyWithBudget 预算已知的处置主流程
func (a *App) ctxApplyWithBudget(body, src map[string]any, mode int, budget CtxBudget, key map[string]any) CtxApplyResult {
	res := CtxApplyResult{Body: body}

	msgs, ok := body["messages"].([]any)
	if !ok || len(msgs) == 0 {
		return res
	}
	ratio := ctxCharsRatio(src)
	est := EstTokensMessages(msgs, ratio)
	toolsTokens := EstTokensTools(body["tools"])

	// 预算未知（窗口没配）：不可能判断「是否超限」，一律放行 + 告警。
	// 这里拒绝等于把「未填窗口」的渠道全部锁死，那不是需求要的「超限拒绝」。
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

	// 超限。默认**直接拒绝**（2026-11-28 需求）：
	// 只有管理员显式开了「接受降智」才裁剪放行（2026-11-29 收紧：
	// 平衡/保护模式不再自带放行，处置只看开关）。
	// 未开开关 = 拒绝，且文案要告诉调用方怎么改（见 contextaccept.go）。
	if !a.CtxTrimAllowed(key) {
		res.Warned, res.Note = a.ctxWarnIfNeeded(est+toolsTokens, budget, mode)
		res.Reject = a.ctxOverflowReject(est+toolsTokens, msgBudget, budget)
		return res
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

// CtxApplyToBody 便捷封装：直接返回处理后的 body（拒绝时返回原 body 并由调用方检查）
func (a *App) CtxApplyToBody(body map[string]any, src map[string]any, model string) map[string]any {
	return a.CtxApply(body, src, model, nil).Body
}

var _ = strings.TrimSpace
