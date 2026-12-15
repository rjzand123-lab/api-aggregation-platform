// 流式失败「写什么给客户端」：没发过响应头就写普通 JSON 错误（真实状态码），
// 已发过响应头就只能补一条流内错误帧。
//
// 从 streamfail.go 拆出：那里判「这次算不算失败」，这里决定「失败用什么形状
// 表达」。两件事的改动理由完全不同，混在一起改一件要翻另一个。
package httpsrv

import (
	"io"
	"net/http"

	"aiapigo/internal/app"
)

// writeStreamFailResult 流式失败收尾：按「响应头是否已发出」二选一。
// 未发头 → 写真实状态码 + JSON 错误体；已发头（含保活先开流）→ 补流内错误帧。
func writeStreamFailResult(w http.ResponseWriter, out app.StreamOutcome, isResponses, isAnthropic bool, msg, typ string, code int) {
	// 保活已提前开了流（stream_prelude.go）时，状态码已锁定 200，
	// 再写 JSON 错误体只会污染已开的 SSE 流，所以同样走流内错误帧。
	if !out.HeadersSent && !preludeFired(w) {
		if isAnthropic {
			// Anthropic 客户端不认 OpenAI 的形状（见 anthropicfail.go 的说明）
			anthropicAPIError(w, code, msg, typ)
			return
		}
		writeClientError(w, code, msg, typ)
		return
	}
	if flusher, ok := w.(http.Flusher); ok {
		writeStreamError(w, flusher, isResponses, isAnthropic, msg, typ, code)
	}
}

// writeStreamError 往已开流的响应里补协议合法的错误事件，三种形状：
// chat 用 data: {"error":{...}} + [DONE]；anthropic / responses 用 event: error。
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
