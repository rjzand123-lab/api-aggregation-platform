// 上游 400 的两级自动修复重试：思考形态转换 / 非标准字段逐级剥离。
//
// 从 failover_attempt.go 拆出（原文件超 200 行硬上限）。
// 两者都是「收到 400 后自动修一遍再试」，但修复策略完全不同，故独立成文件。
package app

import (
	"context"
)

// retryWithSuggestedForm 上游点名正确思考形态时，转换后重试一次
//
// 为什么要插在剥离之前：剥离只能让请求跑通，**思考控制彻底丢失**
// ——客户端要的开关与档位全部作废，只是不再报错。而错误信息本身
// 已说明「换成 reasoning_effort 就能表达同一意图」，转换明显更优：
// 既保证请求可用，又保住用户意图。转不了才落到下面的剥离级。
func (a *App) retryWithSuggestedForm(ctx context.Context, src, sk map[string]any, keyPlain string,
	body map[string]any, at *AttemptResult, clientModel string, stream bool) *AttemptResult {

	if at.OK || at.HTTP != 400 {
		return at
	}
	form := suggestFormFromError(string(at.Body))
	if form == "" {
		return at
	}
	converted := ConvertBodyToForm(body, form)
	if converted == nil {
		return at
	}
	if retry := a.attempt(ctx, src, sk, keyPlain, converted, stream); retry.OK || retry.HTTP != 400 {
		// 这是 400 换来的第一手形态事实，比基线猜测可靠，
		// 记下来让后续同源请求在准备阶段就按对形态渲染。
		a.recordSuggestedForm(intOf(src, "id"), clientModel, form)
		return retry
	}
	return at
}

// retryWithDegradedBody 上游 400 且像参数问题时，逐级降级重试
//
// 为什么要「逐级」而不是一次砍到底（2026-11-23 实测结论）：
// 不同上游对非标准字段的容忍度差别很大。实测同一份带
// {preserve_thinking:true, reasoning_effort:"low"} 的请求：
//
//	deepseek-v4-flash / glm / spark / agnes → 200（忽略不认识的字段）
//	moss(api.mosi.cn)                      → 400（严格校验，多一个就整体拒绝）
//
// 所以不能一律删字段（会白白丢掉支持上游的能力，比如宝塔 Agent
// 靠 preserve_thinking 拿思考过程），正确做法是「先原样试，
// 被拒了再逐步剥离最可疑的非标准字段」，谁支持就留给谁。
//
// 三级降级，每级只在上一次仍 400 时才继续：
//  1. 清洗 messages（去 reasoning_content / 空 assistant）
//  2. 再剥离非标准顶层字段（preserve_thinking 等）
//  3. 最后才放弃（交给客户端）
func (a *App) retryWithDegradedBody(ctx context.Context, src, sk map[string]any, keyPlain string,
	body map[string]any, at *AttemptResult, stream bool) *AttemptResult {

	if at.OK || at.HTTP != 400 || !upstreamInvalidParam(string(at.Body)) {
		return at
	}
	// ① 清洗消息
	if cleanBody := sanitizeChatMessages(body); cleanBody != nil {
		if retry := a.attempt(ctx, src, sk, keyPlain, cleanBody, stream); retry.OK || retry.HTTP != 400 {
			at = retry
		}
	}
	// ② 仍 400：剥离上游可能不认的非标准字段，再试一次
	if !at.OK && at.HTTP == 400 {
		if stripped, removed := StripUnsupportedFields(body); stripped != nil {
			if retry := a.attempt(ctx, src, sk, keyPlain, stripped, stream); retry.OK || retry.HTTP != 400 {
				at = retry
				// 记录该源实际不认这些字段，供后续同源请求直接预剥离，
				// 避免每次都要先撞一次 400 才降级。
				a.markUnsupportedFields(intOf(src, "id"), removed)
			}
		}
	}
	return at
}
