// 本文件由 failover_attempt.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"context"
)

// sendAndRepair 发出请求，并在收到 400 时按两级策略自动修复重试
//
// 三步顺序不能变：
//  1. 发请求（带「该源已知不认的字段」预剥离，省掉一次必然失败的往返）
//  2. 若上游明确拒绝「关闭思考」→ 记住该源没这能力，后续请求准备阶段就拒
//  3. 若上游点名了正确思考形态 / 像是参数问题 → 转换或逐级剥离后重试
func (a *App) sendAndRepair(ctx context.Context, src, sk map[string]any, keyPlain string,
	body map[string]any, stream bool, clientModel string) *AttemptResult {

	// 若该源此前已探测出「不认某些非标准字段」，这里预先剥离再发，
	// 避免每个请求都先撞一次 400 才降级（省掉一次必然失败的往返）。
	// 没有记录时返回 nil，body 原样使用——支持这些字段的源不受影响。
	// 思考兼容策略必须在**第一次发送之前**取出来：BuildRequest 会把私有键
	// 从 body 里删掉（防泄漏），之后再也读不到了。取晚一步的后果是
	// 「原样透传」模式的密钥在 400 重试时被悄悄换算成别的档位。
	thinkPolicy := ThinkPolicyFor(body)

	sendBody := body
	if stripped := a.PreStripKnownFields(body, intOf(src, "id")); stripped != nil {
		sendBody = stripped
	}

	at := a.attempt(ctx, src, sk, keyPlain, sendBody, stream)
	if at != nil && at.RiskBlocked { return at }

	// 上游明确拒绝「关闭思考」：不是网关翻译错了，而是该源确实没这能力。
	// 记住它，后续请求直接在准备阶段拒绝，不再白打一次上游。
	if !at.OK && at.HTTP == 400 && ThinkingDisableRejected(at.Body) {
		a.recordThinkingDisableUnsupported(intOf(src, "id"), clientModel)
		at.Error = "该渠道不支持关闭思考（上游原文：" +
			TruncRunes(string(at.Body), 120) + "）"
	}

	// 上游点名了**正确的思考形态**（实测 AMD 源原文：
	//   "thinking" is not supported ... Use "reasoning_effort" ...
	//    to control thinking.）：先把请求转换过去重试，而不是直接剥离。
	at = a.retryWithSuggestedForm(ctx, src, sk, keyPlain, body, at, clientModel, stream)

	// 上游拒绝思考档位 / 拒绝关闭思考：按它回的支持集合换算后再试一次。
	// 必须排在剥离之前——剥离只能让请求跑通，思考控制会彻底丢失。
	at = a.retryWithConvertedEffort(ctx, src, sk, keyPlain, body, at, stream, thinkPolicy)

	// 上游 400 且错误像参数问题：逐级降级重试
	return a.retryWithDegradedBody(ctx, src, sk, keyPlain, body, at, stream)
}
