// 流式路径的失败收尾：把上游流内错误写回客户端，并按失败记账。
//
// ## 修的是什么
//
// 改造前：PipeStream* 系列把上游的错误帧（Trae 的 event:error、
// 豆包的 STREAM_ERROR、Qoder 的 error chunk）采集进 StreamOutcome.ErrMsg，
// 而 internal/httpsrv 里**没有任何地方读它**（全仓 grep 零命中）。
// 于是客户端看到的是：
//
//	HTTP 200 + 半截正文 + 正常的 finish_reason + [DONE]
//
// 客户端据此认为「回答完成了」，而实际上游是限流/额度用尽/上下文超限。
// 平台侧更糟：finishLog(..., success=true, ...) 照常扣费。
//
// 现在：ErrMsg 非空即判本次请求失败——
//
//	· 客户端收到明确的错误：头还没发就写真实状态码 + JSON 错误体，
//	  已流了半截则补一条流内错误帧（各协议各自的形状）
//	· 日志记 failure，不扣费
//
// ## 错误用哪种形状写
//
// 取决于**响应头有没有发出去**（见 streamfail_write.go）：
//
//	没发头（上游一个字节都没吐）→ 普通 JSON 错误 + 真实状态码 502/上游码。
//	    状态码此时还改得动，SDK 会正常重试/报错，而不是把「200 + 空流」当成功。
//	已发头（流了半截才失败）→ 只能补流内错误帧：响应头与状态码已上线，改不了。
//	    三种协议各写各自的合法形状，而不是塞一个 chat 形状的 JSON
//	    （Anthropic/Responses 客户端会解析失败）。
//
// 改造前没有第一条：pipeStream 一进门就 WriteHeader(200)，于是所有失败都是
// 「200 + 流内错误帧」，上游零字节时客户端拿到的就是伪成功。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// streamFailed 本次流式转发是否应判失败
//
// 三个来源，优先级从高到低：
//  1. ErrMsg  —— 上游在流内报的业务错误（限流/额度/上下文超限），最明确
//  2. Err     —— 读上游流出错（连接中断、超时）
//  3. 都没有   —— 不算失败（正常结束，或客户端自己断开）
func streamFailed(out app.StreamOutcome) bool {
	return out.ErrMsg != "" || out.Err != nil
}

// streamFailReason 取失败原因（给日志与错误帧用）
func streamFailReason(out app.StreamOutcome) string {
	if out.ErrMsg != "" {
		return out.ErrMsg
	}
	if out.Err != nil {
		return out.Err.Error()
	}
	return ""
}

// streamNoContent 本次流式转发是否「上游 2xx 但整条流没产出任何内容」
//
// 判据只看一个事实：StreamOutcome.ContentSeen 为假——空流、只有 `data: [DONE]`、
// 只有心跳注释，三种都满足。
//
// 为什么判据仍是 ContentSeen 而不是 WroteAny：两者现在（2026-12-07 起）在
// 正常流与空流上都一致，但语义不同——WroteAny 说的是「网关写没写字节」，
// ContentSeen 说的是「上游给没给内容」。将来若有哪条路径又替客户端补了帧
// （比如新的收尾逻辑），WroteAny 会先变真，空流就会被漏判；
// 判据压在语义更稳的那一个上。
//
// 为什么必须单独判（审查 06 🟡3）：改造前这条路径既不算失败也不算空响应，
// streamFailed 只认 ErrMsg/Err，于是「上游 200 + 零内容」被判成功：
// 客户端拿到 200 + 空流 + 正常 [DONE]（伪成功），平台照常 finishLog 扣费。
//
// 客户端自己断开（ClientAborted）不算：那不是上游的错，也不该补错误帧。
func streamNoContent(out app.StreamOutcome) bool {
	return !out.ContentSeen && !out.ClientAborted && !streamFailed(out)
}

// chatStreamEmpty 空流收尾（chat / responses 端点）
//
// 三件事必须一起做，少一件就还是「伪成功」：
//  1. at.NoContent = true —— 这是 failover 层的换号/换源判据（见 app/no_content.go）
//     与 applyResponseState 判 empty_no_content 的依据；
//  2. 把失败写回客户端 —— 正常情况下 out.HeadersSent 为假（一个字节都没发，
//     响应头也被推迟了），于是写的是**真实 502 + JSON 错误**，客户端 SDK
//     会正常重试/报错；只有在「已经发过头」的兜底场景才退回流内错误帧
//     （见 streamfail_write.go）；
//  3. 记失败日志、**不走 finishLog** —— 没产出内容就不该扣费。
func (s *Server) chatStreamEmpty(w http.ResponseWriter, r *http.Request, res *app.FailoverResult,
	at *app.AttemptResult, model string, isResponses bool, bag *app.QualityBag, qmeta qualityMeta, out app.StreamOutcome) {
	at.NoContent = true
	code := 502
	writeStreamFailResult(w, out, isResponses, false,
		"模型 "+model+" "+streamErrorMessage("", code), upstreamFailType(code, ""), code)
	s.applyResponseState(bag, at, true, r, false, app.Usage{}, "", nil)
	qmeta.Quality = bag.Snapshot()
	s.logFailure(res, res.Client, model, true, code,
		"上游 2xx 但整条流零内容（空流 / 仅 [DONE]），已按失败处理、不扣费", at.Body, qmeta)
}

// streamFailCode 本次失败对外的 HTTP 状态码
//
// 上游给了 4xx/5xx 就沿用它（客户端据此决定要不要重试），
// 上游是 2xx 但流内报错（业务错误信封）则用 502——
// 「上游说成功但实际没成功」对外就是网关侧的上游异常。
func streamFailCode(at *app.AttemptResult) int {
	if at != nil && at.HTTP >= 400 {
		return at.HTTP
	}
	return 502
}

// chatStreamFailure 流式失败收尾：把失败写回客户端（真实错误码 JSON 或流内
// 错误帧，见 streamfail_write.go）+ 记失败日志（不扣费）
func (s *Server) chatStreamFailure(w http.ResponseWriter, r *http.Request, res *app.FailoverResult, at *app.AttemptResult, model string, isResponses bool, bag *app.QualityBag, qmeta qualityMeta, out app.StreamOutcome) {
	code := streamFailCode(at)
	reason := streamFailReason(out)
	// 流内错误的业务码要从 ErrMsg 里现取：at.UpstreamCodeNorm 是发请求
	// 那一刻按**响应体**解析的，而流式响应此时还没读，那里必然是空的。
	// 上游把 4026/4008 这类码放在流内错误帧里，不重新解析就永远识别不到。
	rawCode, normCode := app.UpstreamCodePair([]byte(reason))
	if normCode == "" {
		normCode = at.UpstreamCodeNorm
	}
	// 上游排队：改判 429 + Retry-After。外层 403 会让客户端当成鉴权失败
	// 直接放弃，而真实情况只是等 30 秒（Qoder 10605 / RESOURCE_LIMIT）。
	if queueSec := queueRetryAfter(at, reason); queueSec > 0 {
		code = 429
		normCode = app.CodeUpstreamQueue
		w.Header().Set("Retry-After", app.Itoa(queueSec))
	}
	typ := upstreamFailType(code, normCode)
	// 文案优先用登记表里那条「怎么做」：上游在流内报业务码时
	// （Trae 4026 上下文超限 / 4008 额度用尽），只说「请稍后重试」
	// 会把用户引向错误动作——上下文超限是永远等不来的。
	msg := ""
	if hint := errDocHint(normCode); hint != "" {
		msg = "模型 " + model + " " + hint
	} else {
		msg = streamErrorMessage(reason, code)
	}

	// 头还没发出去（首帧前就失败）→ 真实 502 + JSON；已发头 → 流内错误帧。
	writeStreamFailResult(w, out, isResponses, false, msg, typ, code)

	// 响应状态：**显式覆盖**，不能让 applyResponseState 按 at.OK 判成 ok。
	//
	// at.OK 是「上游回了 2xx」的结论，而流内错误恰恰是「2xx 但没成功」——
	// 交给通用判定会落成 ok，后台按 response_state='ok' 筛选时
	// 这批失败请求会被当成正常请求，与改造前的症状完全一样。
	s.applyResponseState(bag, at, true, r, out.WroteAny, out.Usage, out.Head, nil)
	switch {
	case out.ErrMsg != "":
		bag.State(app.RespErrEnvelope)
	case out.Err != nil:
		bag.State(app.RespTransport)
	}
	qmeta.Quality = bag.Snapshot()

	// 额度耗尽回写账号冷却（2026-12-10）：
	// 这类上游用 200 + 流内错误帧报「额度用尽」，failover 层当时只看到 200，
	// 账号从未被冷却，会话又固定绑在它上面 → 同一段对话连续撞同一把空账号。
	// 判据与冷却时长复用 app 侧同一份实现，这里只负责在失败收尾时调用。
	s.markQuotaCooldownFromFailure(res, reason)
	s.markQueueCooldownFromFailure(res, reason)

	// 失败日志：错误文案用上游原文（含业务码），落库供管理员排查
	logMsg := reason
	if code := rawCode; code != "" {
		logMsg = "上游业务码 " + code + "：" + logMsg
	} else if at.UpstreamCode != "" {
		logMsg = "上游业务码 " + at.UpstreamCode + "：" + logMsg
	}
	s.logFailure(res, res.Client, model, true, code, logMsg, at.Body, qmeta)
}
