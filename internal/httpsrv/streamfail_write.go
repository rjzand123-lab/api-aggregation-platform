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

// writeStreamFailResult 流式失败收尾：按「响应头是否已发出」二选一
//
// 分歧点只有一个：app.StreamOutcome.HeadersSent（= 是否已经给客户端发过字节）。
//
//	未发头 → 一个字节都没给客户端，状态码还改得动：写**普通 JSON 错误**
//	         （chat/responses 用 OpenAI 形状，anthropic 用 message 形状），
//	         状态码是真实错误码（502，或上游给的 4xx/5xx）。客户端 SDK
//	         据此重试或报错，而不是把「200 + 空内容 + [DONE]」当成成功。
//	已发头 → 响应头与状态码已经上线，改不了：补一条协议合法的流内错误帧，
//	         至少让客户端知道本次生成失败了（历史行为，兜底用）。
//
// 改造前所有流式失败都走后者：pipeStream 一进门就 WriteHeader(200)，
// 于是「上游一个字节都没吐」的请求同样是 200——审查报告里的「伪成功」。
// 现在正常路径走第一条；第二条只在「已经流出半截内容才失败」时命中。
func writeStreamFailResult(w http.ResponseWriter, out app.StreamOutcome, isResponses, isAnthropic bool, msg, typ string, code int) {
	if !out.HeadersSent {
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
