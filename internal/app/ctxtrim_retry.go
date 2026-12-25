// 上游报上下文超限时的现场处置：裁掉最旧历史后同请求重试一次（方案 B）。
//
// 取代「发请求前按换算系数猜会不会超、超了就提前裁」（2026-12-15 需求）：
// 请求原样发上游，真撞超限才当场裁一次并重试，裁完的规模记进自动学习。
package app

import (
	"context"
	"math"
)

// ctxTrimRetryMinMsgs 低于这个条数的不再裁：只剩一问一答时再裁就是删用户的问题
const ctxTrimRetryMinMsgs = 3

// ctxTrimRetryFactor 每次重试保留的比例（按已学到的上限 × 该系数）
//
// 取 0.9 而不是刚好卡在上限：估算与上游真实计数之间永远有误差，
// 贴着上限裁会让「差一点点又超了」反复重试。
const ctxTrimRetryFactor = 0.9

// ctxOverflowTrimRetry 上游报上下文超限时的裁剪重试（方案 B）。
// 阶段 5.4 统一授权：先过 CtxTrimAuthorized（ctx 注入密钥偏好，其次经 pendingID 回查
// client_keys.trim_accept）；拿不到密钥上下文则保守拒绝（不裁剪、不重试）。
func (a *App) ctxOverflowTrimRetry(ctx context.Context, src, sk map[string]any, keyPlain string,
	body map[string]any, at *AttemptResult, stream bool) *AttemptResult {

	if at == nil || at.OK || at.NoContent {
		return at
	}
	// 只处理「上下文超限」这一种失败：别的失败换裁剪没用，反而会删用户历史。
	if !CtxOverflowDetected(at) {
		return at
	}

	// 统一授权：拿不到密钥上下文就保守拒绝（不裁剪、不重试）。
	key, hasKey := a.ctxTrimKeyForRetry(ctx)
	if !hasKey || !a.CtxTrimAuthorized(key) {
		DebugEmit("INFO", "gateway", "ctx_trim_denied",
			"上游报上下文超限但本次未授权裁剪，原样返回上游错误（源="+Itoa(intOf(src, "id"))+"）", "")
		return at
	}

	srcID := intOf(src, "id")
	model := strOf(body, "model")
	msgs, ok := body["messages"].([]any)
	if !ok || len(msgs) < ctxTrimRetryMinMsgs {
		return at
	}
	curChars := ctxBodyChars(body)
	if curChars <= 0 {
		return at
	}
	// 这次规模已经证实接不住，记下来（上限往下压）
	a.CtxCapRecordFail(srcID, model, curChars)

	// 目标：手动填的字符预算优先；没填就按已学到的成功规模收口。
	budget := a.ctxTrimBudgetForSrc(src, srcID, model, curChars)
	if budget <= 0 || budget >= curChars {
		return at
	}
	trimmed := TraeTrimMessages(msgs, budget)
	if len(trimmed) >= len(msgs) {
		return at // 没裁掉任何东西（system 已占满），重试也过不了
	}
	// tool 配对完整性：TraeTrimMessages 内部已调 dropOrphanToolMessages 清孤儿 tool，
	// 不破坏 assistant.tool_calls 与 tool 结果的配对。
	nb := copyMap(body)
	nb["messages"] = trimmed
	newChars := ctxBodyChars(nb)
	if newChars <= 0 || newChars >= curChars {
		return at
	}

	// TrimInfo 记录（AttemptResult 无 TrimInfo 字段、failover.go 不在本代理改动范围，
	// 故写诊断日志；条数与 token 估算口径与 CtxApply 一致）。
	beforeToks := estimateBodyTokens(body, model)
	afterToks := estimateBodyTokens(nb, model)
	trimInfo := &TrimInfo{
		BeforeMessages: len(msgs),
		AfterMessages:  len(trimmed),
		BeforeTokens:   beforeToks,
		AfterTokens:    afterToks,
		Reason:         "overflow",
		Authorized:     true,
	}
	DebugEmit("WARN", "gateway", "ctx_trim_overflow_retry",
		"上游报上下文超限，已授权裁剪 "+Itoa(trimInfo.BeforeMessages-trimInfo.AfterMessages)+
			" 条消息后重试（token "+Itoa(int(beforeToks))+"→"+Itoa(int(afterToks))+"）", "")

	retry := a.attempt(ctx, src, sk, keyPlain, nb, stream)
	if retry != nil && retry.OK && !retry.NoContent {
		// 裁到这个规模能过 → 记为该模型成功过的规模下限（只上调）
		a.CtxCapRecordOK(srcID, model, newChars)
		retry.TrimmedForOverflow = true
		return retry
	}
	return retry
}

// ctxTrimBudgetFor 本次重试该裁到多少字符
//
// 优先用已学到的「成功过多少」；还没学到时按当前规模减半——
// 宁可一次裁多些也要让这次请求活下来，用户看到的是「回答变短」而不是失败。
func (a *App) ctxTrimBudgetFor(sourceID int, model string, curChars int) int {
	rec := a.CtxCapLookup(sourceID, model)
	if rec.MaxOKChars > 0 {
		b := int(math.Floor(float64(rec.MaxOKChars) * ctxTrimRetryFactor))
		// 学到的值不该等于当前规模：那样裁了也没用
		if b < curChars {
			return b
		}
	}
	return int(math.Floor(float64(curChars) * 0.5))
}