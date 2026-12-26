// 单个密钥的尝试流程：抢独占租约 → 发请求 → 400 降级重试 → 结果分类。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"aiapigo/internal/risk"
	"context"
)

// keyAttemptOutcome 单密钥尝试的结果分类
type keyAttemptOutcome int

const (
	outcomeOK           keyAttemptOutcome = iota // 成功
	outcomeClientFault                           // 400 客户端参数错误 → 立即短路，不再换密钥/源
	outcomeQuota                                 // 额度耗尽 → 长冷却
	outcomeRateLimited                           // 限流
	outcomeStreamOK                              // 流式已输出内容 → 短路
	outcomeFailed                                // 其它失败 → 继续试下一把
	outcomeSourceReject                          // 上游按内容/渠道策略拒绝本请求 → 停本源，换源
)

// tryOneKey 尝试单个密钥，返回结果与分类
//
// 调用方（trySourceKeys）负责根据分类决定「继续 / 短路返回 / 标记冷却」。
func (a *App) tryOneKey(ctx context.Context, src, sk map[string]any, body map[string]any, stream bool,
	clientModel string, bctx bindCtx, lockedKeyID int) (*AttemptResult, keyAttemptOutcome) {

	keyID := intOf(sk, "id")

	// 最终发送前闸门：这里看到的是已经按本源能力重建、即将序列化的 body。
	// 传入这一把实际密钥：源/档位/账号白名单都按「真要发的账号」判定，
	// 而不是入口时选中的初始源。必须在租约、解密与 HTTP 之前返回，
	// 且不能进入任何密钥冷却分支。
	if verdict := a.RiskAssess(ctx, src, sk, body, nil, "upstream_attempt"); verdict != nil &&
		verdict.Action == risk.ActionBlock {
		return &AttemptResult{
			OK: false, HTTP: 451, RiskBlocked: true, RiskVerdict: verdict, RiskBody: body,
			UpstreamCodeNorm: "content_blocked",
			ClientMessage:    ModerationBlockMessageFor(RiskScopeFromContext(ctx).AutoBan),
			Error:            "本地内容安全判定拦截，未发送上游",
		}, outcomeClientFault
	}

	// 密钥独占（第 14 条）：该密钥正被另一个请求使用 → 本轮越过它。
	// 详细决策记录已移入知识库与提交说明。
	if busy, release := a.acquireKeyLease(keyID, bctx.Exclusive, lockedKeyID); busy != nil {
		return busy, outcomeFailed
	} else if release != nil {
		defer release()
	}

	keyPlain := a.KeyDecrypt(strOf(sk, "key_value"))
	if keyPlain == "" {
		return nil, outcomeFailed
	}

	at := a.sendAndRepair(ctx, src, sk, keyPlain, body, stream, clientModel)
	if at != nil && at.RiskBlocked {
		// 本地拦截不是上游失败：不做 400 修复、限流/额度分类或密钥冷却。
		return at, outcomeClientFault
	}

	// 成功判定必须排除「2xx 但零内容」：NoContent 由 attempt 层
	// （no_content.go）或流式收尾置位，它不是成功——放它过就会短路掉
	// 换密钥/换源，客户端拿到空回复而日志显示一切正常（审查 06 🟡3）。
	// 落到下面的 classifyFailure → finalOutcome 后，isUpstreamNonClientError(200)
	// 不成立、也不命中限流/额度，因此不会冤枉地冷却这把密钥。
	if at.OK && !at.NoContent {
		a.onKeySuccess(keyID, bctx)
		return at, outcomeOK
	}

	// 上游 400：参数错立即短路；内容/渠道策略拒绝交给换源（判据见 rejectpolicy.go）
	if at.HTTP == 400 {
		return a.handle400(src, sk, at, clientModel, stream)
	}

	// 失败后果分类：额度耗尽 / 限流分流 / 其它上游失败的冷却标记
	return a.classifyFailure(src, sk, at, stream)
}

// classifyFailure 失败后果分类：额度耗尽 / 限流分流 / 其它上游失败的冷却标记
// 详细决策记录已移入知识库与提交说明。
func (a *App) classifyFailure(src, sk map[string]any, at *AttemptResult, stream bool) (*AttemptResult, keyAttemptOutcome) {
	keyID := intOf(sk, "id")
	DebugEmit("WARN", "gateway", "upstream_failure",
		"上游尝试失败：源="+Itoa(intOf(src, "id"))+" key="+Itoa(keyID)+
			" HTTP="+Itoa(at.HTTP)+" 原因="+at.Error,
		string(at.Body))
	// 新引擎启用时按失败策略表记录熔断计数并取动作（legacy 不下发此逻辑）。
	dispatchOn := a.DispatchEnabled()
	var policy FailurePolicy
	if dispatchOn {
		policy = a.recordDispatchFailureSignals(src, sk, at, at.Streamed)
	}
	// 额度耗尽（402 或响应体命中关键词）：不是限流，等到每日刷新时刻才恢复。
	// 必须在「限流码」判断**之前**并且互斥：402 命中额度就不该再按 60 秒冷却。
	if QuotaExhausted(src, at.HTTP, at.Body) {
		// 反代账号被判额度耗尽前先实时查积分：还有余额说明是上游误报/限流文案，不锁账号（2026-12-19）。
		if a.RelayCreditsStillAvailable(src, sk) {
			kcs := a.KeyCooldownSec(src)
			a.KeyCooldownMark(keyID, &kcs)
		} else if sec := a.QuotaCooldownMark(src, keyID); sec > 0 {
			return at, outcomeQuota
		}
	}

	// 排队中（上游 10605 / RESOURCE_LIMIT）：上游明说「等 N 秒再来」。
	//
	// 必须排在 401/403 分支之前：这类响应的外层码是 403，走通用分支会被
	// 判成「凭据失效」并锁源 30 分钟——而真实原因只是套餐容量排队，
	// 30 秒后就能正常调用（request_logs 124499/124500 实测）。
	if sig := UpstreamQueueSignal(at.Body, []byte(at.Error)); sig.Queued {
		sec := QueueRetrySeconds(sig)
		at.RetryAfter = sec
		a.QueueCooldownMark(src, keyID, sec)
		return at, outcomeFailed
	}

	// 限流码：按「分钟级」还是「日级」分流处理（2026-11-23 修复封号风险）
	// 详细决策记录已移入知识库与提交说明。
	if RateLimitCodes(src)[at.HTTP] {
		// 限流码里也可能藏着「额度已用尽」（2026-11-28 线上实证）：
		// 详细决策记录已移入知识库与提交说明。
		quotaWord := quotaBodyMatch(QuotaKeywords(src), at.Body)
		// 反代账号实时积分 > 0：上游说额度没了但账号还有钱，不锁一整天，按普通限流短冷却（2026-12-19）。
		creditsLeft := quotaWord && a.RelayCreditsStillAvailable(src, sk)
		if quotaWord && !creditsLeft {
			sec := a.LongRateLimitMark(src, keyID, at.RetryAfter)
			logQuotaOrRateLimit("额度耗尽(429)", keyID, intOf(src, "id"), sec, at.RetryAfter)
			return at, outcomeQuota
		}
		if !creditsLeft && isLongRateLimit(at.RetryAfter, at.Body) {
			sec := a.LongRateLimitMark(src, keyID, at.RetryAfter)
			logQuotaOrRateLimit("日级限流", keyID, intOf(src, "id"), sec, at.RetryAfter)
			return at, outcomeRateLimited
		}
		// 限流冷却时长按源可配（默认 60 秒，见 cooldown_sec.go）
		kcs := a.KeyCooldownSec(src)
		a.KeyCooldownMark(keyID, &kcs)
	}

	// 其它「非客户端参数错误」的上游失败（401/403/404/5xx/网络错误）：
	// 详细决策记录已移入知识库与提交说明。
	if isUpstreamNonClientError(at.HTTP) && !RateLimitCodes(src)[at.HTTP] {
		// 401/403/5xx 这类也按可配置时长冷却：默认仍是 60 秒，
		// 管理员若把该源配成一天，说明他清楚这些 key 短期救不回来。
		// 新引擎按策略表冷却动作执行：仅 key/quota 动作才锁账号（渠道级退避由 failover 处理）。
		if !dispatchOn || policy.Cooldown == CooldownKey || policy.Cooldown == CooldownQuota {
			kcs := a.KeyCooldownSec(src)
			a.KeyCooldownMark(keyID, &kcs)
		}
	}

	out := finalOutcome(at, stream)
	if dispatchOn && !policy.SwitchAccount && out == outcomeFailed {
		// 策略表要求不换账号：停本源剩余账号，交给外层按 SwitchChannel 决定是否换源。
		return at, outcomeSourceReject
	}
	return at, out
}

// finalOutcome 兜底分类：流式已输出 → 短路；否则继续试下一把
//
// 流式必须「仅 2xx 且已输出内容」才短路，否则客户端会收到两段回复。
func finalOutcome(at *AttemptResult, stream bool) keyAttemptOutcome {
	if stream && at.HTTP > 0 && at.HTTP < 400 && !at.NoContent {
		return outcomeStreamOK
	}
	return outcomeFailed
}

// onKeySuccess 密钥成功后的收尾：清冷却 + 更新会话绑定
func (a *App) onKeySuccess(keyID int, bctx bindCtx) {
	a.KeyCooldownClear(keyID)
	// 成功即解除额度耗尽冷却：说明「今天额度用完了」这个判断已经不成立
	// （上游可能重置了额度、或该账号换了计费方式）。
	a.QuotaCooldownClear(keyID)
	if a.DispatchEnabled() {
		a.CircuitRecordSuccess("channel", bctx.SourceID)
		a.CircuitRecordSuccess("account", keyID)
	}
	// 会话粘性：把「这次成功的密钥」记到该会话上。
	// 详细决策记录已移入知识库与提交说明。
	if bctx.Affinity && bctx.Fingerprint != "" {
		// 2026-11-30 整改：改为写**全局会话绑定**（channel+account 组合）。
		// 详细决策记录已移入知识库与提交说明。
		a.CommitSessionRouteWithSession(bctx.ClientKeyID, bctx.Fingerprint, bctx.BoundRoute,
			bctx.SourceID, keyID, bctx.MsgCount, bctx.ClientModel, bctx.SessionID, bctx.SessionIDSource)
		a.SessionBindSet(bctx.ClientKeyID, bctx.SourceID, bctx.Fingerprint, keyID, bctx.MsgCount)
	}
}

// shortCircuitOn400 上游 400 参数错误的短路处理
// 详细决策记录已移入知识库与提交说明。
func (a *App) shortCircuitOn400(src, sk map[string]any, at *AttemptResult, clientModel string, stream bool) *AttemptResult {
	at.LastSource = src
	at.LastKey = sk
	// 400 直接返回客户端，所以这里必须给出脱敏文案
	// （否则上层只能回落到「上游请求失败，请稍后重试」，
	//  用户就不知道是自己的参数要改）。
	at.ClientMessage = a.publicFailMessage(at, clientModel, stream)
	return at
}

// ---- 合并自 failover_attempt_part2.go ----

// 本文件由 failover_attempt.go 按职责拆分而来（原文件超 200 行硬上限）。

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
	if at != nil && at.RiskBlocked {
		return at
	}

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
