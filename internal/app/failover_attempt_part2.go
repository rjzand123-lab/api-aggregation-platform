// 本文件由 failover_attempt.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"context"
)

// sendAndRepair 发请求，并在 400 时按固定顺序修复重试（预剥离 → 思考形态 → 降级）。
func (a *App) sendAndRepair(ctx context.Context, src, sk map[string]any, keyPlain string,
	body map[string]any, stream bool, clientModel string) *AttemptResult {

	// 已知不认的字段预先剥离；思考兼容策略必须在首次发送前取出（BuildRequest 会删私有键）。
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
	at = a.retryWithDegradedBody(ctx, src, sk, keyPlain, body, at, stream)

	// 上游说上下文太长：裁掉最旧历史后重试一次（方案 B，2026-12-15）
	return a.ctxOverflowTrimRetry(ctx, src, sk, keyPlain, body, at, stream)
}
