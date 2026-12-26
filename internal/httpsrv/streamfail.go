// 流式路径的失败收尾：上游流内报错必须让客户端看见并按失败记账。
// 头未发出 → 真实状态码 + JSON；已发出 → 补协议合法的流内错误帧（见 streamfail_write.go）。
// 上游 2xx 但零内容同样判失败、不扣费；排队/限流改判 429 + Retry-After。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
	"aiapigo/internal/observability"
)

// streamFailed 本次流式转发是否应判失败：ErrMsg（流内业务错误）优先，其次 Err（读流失败）。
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

// streamNoContent 上游 2xx 但整条流没产出内容（空流 / 仅 [DONE]）时判失败。
// 判据用 ContentSeen 而非 WroteAny（后者只说明网关写没写字节）；客户端自己断开不算。
func streamNoContent(out app.StreamOutcome) bool {
	return !out.ContentSeen && !out.ClientAborted && !streamFailed(out)
}

// chatStreamEmpty 空流收尾：置 NoContent 标志、把失败写回客户端、记失败日志且不扣费。
// 判据与写出形状复用 streamFailed / writeStreamFailResult，不另造一份。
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
	// 排队与限流都改判 429 + Retry-After：502 会被客户端当成可立即重试。
	queueSec := queueRetryAfter(at, reason)
	rateSec := rateLimitRetryAfter(at, reason, normCode)
	switch {
	case queueSec > 0:
		code = 429
		normCode = app.CodeUpstreamQueue
		w.Header().Set("Retry-After", app.Itoa(queueSec))
	case rateSec > 0:
		code = 429
		normCode = app.CodeUpstreamRateLimit
		w.Header().Set("Retry-After", app.Itoa(rateSec))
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
	// 限流优先：Trae 的限流文案先按限流冷却，不落进额度关键词。
	if rateSec > 0 {
		s.markRateLimitCooldownFromFailure(res, reason)
	} else {
		s.markQuotaCooldownFromFailure(res, reason)
		s.markQueueCooldownFromFailure(res, reason)
	}

	// 失败日志：错误文案用上游原文（含业务码），落库供管理员排查
	logMsg := reason
	if code := rawCode; code != "" {
		logMsg = "上游业务码 " + code + "：" + logMsg
	} else if at.UpstreamCode != "" {
		logMsg = "上游业务码 " + at.UpstreamCode + "：" + logMsg
	}
	// 流内报错也进调试面板：此时响应头已发出（状态码 200），通用采集只看
	// 状态码抓不到；未发头时走的是 >=400 的 JSON，已有 debugCapture 兜底。
	if out.HeadersSent || preludeFired(w) {
		raw := reason
		if DebugEnabled() && at != nil && len(at.Body) > 0 {
			raw = reason + "\n上游响应体：" + string(at.Body)
		}
		path, method := "", ""
		rid := ""
		if r != nil {
			path, method = r.URL.RequestURI(), r.Method
			rid = observability.RequestIDFrom(r.Context())
		}
		s.AppendDebugLog(DebugLogEntry{
			RequestID: rid,
			Level:     "WARN", Screen: "gateway", Action: "stream_failure", Method: method,
			Path: path, Status: code, Msg: logMsg, Raw: app.TruncRunesEllipsis(raw, 4096),
		})
	}
	s.logFailure(res, res.Client, model, true, code, logMsg, at.Body, qmeta)
}
