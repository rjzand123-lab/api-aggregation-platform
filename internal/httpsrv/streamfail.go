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
//   · 客户端收到一条明确的错误帧（各协议各自的形状）
//   · 日志记 failure，不扣费
//
// ## 为什么只能写「流内错误帧」
//
// 响应头（含 HTTP 状态码）在 pipeStream 第一次 Write 时就已发出，
// 之后无法更改。流式一旦开流，错误只能用流内事件表达。
// 这也是为什么客户端必须能识别这帧——所以三种协议各写各自的合法形状，
// 而不是塞一个 chat 形状的 JSON（Anthropic/Responses 客户端会解析失败）。
package httpsrv

import (
	"io"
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

// writeStreamError 往已开流的响应里补一条协议合法的错误事件
//
// 三种客户端协议的错误帧形状完全不同，写错了客户端会整条流解析失败：
//
//	chat      data: {"error":{...}}            + data: [DONE]
//	anthropic event: error / {"type":"error","error":{...}}
//	responses event: error / {"type":"error","error":{...}}
func writeStreamError(w io.Writer, flusher http.Flusher, isResponses, isAnthropic bool, msg, typ string, code int) {
	var frame string
	if isResponses || isAnthropic {
		body, err := marshalNoEscape(protocolErrorEnvelope(msg, typ, code))
		if err != nil {
			return
		}
		frame = "event: error\ndata: " + body + "\n\n"
	} else {
		body := streamErrorPayload(msg, typ, code)
		if body == "" {
			return
		}
		// chat 客户端读到 error 帧即应终止；仍补 [DONE] 是为了让
		// 那些「忽略 error 字段只看流是否结束」的客户端能正常收尾，
		// 不至于卡在读取上直到超时。
		frame = "data: " + body + "\n\ndata: [DONE]\n\n"
	}
	_, _ = io.WriteString(w, frame)
	if flusher != nil {
		flusher.Flush()
	}
}

// chatStreamFailure 流式失败收尾：补错误帧 + 记失败日志（不扣费）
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

	if flusher, ok := w.(http.Flusher); ok {
		writeStreamError(w, flusher, isResponses, false, msg, typ, code)
	}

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

	// 失败日志：错误文案用上游原文（含业务码），落库供管理员排查
	logMsg := reason
	if code := rawCode; code != "" {
		logMsg = "上游业务码 " + code + "：" + logMsg
	} else if at.UpstreamCode != "" {
		logMsg = "上游业务码 " + at.UpstreamCode + "：" + logMsg
	}
	s.logFailure(res, res.Client, model, true, code, logMsg, at.Body, qmeta)
}
