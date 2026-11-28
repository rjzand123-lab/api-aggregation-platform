// 豆包流式管道（从 response_part2.go 的 pipeStream 分派而来）。
//
// 为什么单独一个管道：豆包上游是「id:/event:/data:」三行帧，帧边界在空行。
// 通用的按行 Scanner 会把 event 行与 data 行拆成两次迭代，转换器拿不到
// 「哪个 event 配哪个 data」；而按行转发又会把 event 行当无 data 事件发出去，
// 严格客户端（OpenAI SDK）遇到会 JSON.parse 失败整条流挂掉。
package app

import (
	"io"
	"net/http"
	"strings"
)

// pipeDoubaoStream 豆包帧流 → 客户端协议
func pipeDoubaoStream(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, isResponses, isAnthropic bool, modelHint string, out StreamOutcome) StreamOutcome {
	conv := NewDoubaoStreamConverter(modelHint)

	// 出向转换器：非 chat 客户端才需要（豆包转出来的已是 chat 帧）
	var toClient clientStreamConv
	var anthConv *AnthropicStreamConverter
	switch {
	case isAnthropic:
		anthConv = NewAnthropicStreamConverter(modelHint)
		toClient = anthConv
	case isResponses:
		toClient = NewResponsesStreamConverter()
	}

	buf := make([]byte, 32*1024)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if s := conv.Feed(string(buf[:n])); s != "" {
				out.WroteAny = true
				if toClient != nil {
					writeConvFrames(w, flusher, toClient, s)
				} else {
					_, _ = io.WriteString(w, s)
					flusher.Flush()
				}
			}
			// 业务错误帧（STREAM_ERROR）到达即停：继续读只会拿到空尾巴
			if conv.SSEError() != "" {
				break
			}
		}
		if err != nil {
			if err != io.EOF {
				out.Err = err
			}
			break
		}
	}

	// 上游错误帧优先上报：此时不补末帧，避免把「限流」包装成正常结束
	if msg := conv.SSEError(); msg != "" {
		out.ErrMsg = msg
		return out
	}

	if fin := conv.Finish(); fin != "" {
		out.WroteAny = true
		if toClient != nil {
			writeConvFrames(w, flusher, toClient, fin)
			if anthConv != nil {
				if u := anthConv.Usage(); u != nil {
					out.Usage = *u
				}
				if r := anthConv.FinishReason(); r != "" {
					out.FinishRsn = r
				}
			}
		} else {
			_, _ = io.WriteString(w, fin)
			flusher.Flush()
		}
	}
	if u := conv.Usage(); u != nil {
		out.Usage = *u
	}
	if out.FinishRsn == "" {
		out.FinishRsn = "stop"
	}
	return out
}

// writeConvFrames 把 chat SSE 文本逐行喂给出向转换器
//
// 出向转换器按 "\n\n" 切帧，逐行喂并补回换行即可还原帧边界。
func writeConvFrames(w http.ResponseWriter, flusher http.Flusher, conv clientStreamConv, sse string) {
	for _, line := range strings.Split(sse, "\n") {
		if line == "" {
			continue
		}
		if s := conv.Feed(line + "\n"); s != "" {
			_, _ = io.WriteString(w, s)
			flusher.Flush()
		}
	}
	_, _ = io.WriteString(w, "")
	flusher.Flush()
}
