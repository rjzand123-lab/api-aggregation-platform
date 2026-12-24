// Anthropic 上游流式管道：按行读 Anthropic SSE，经统一 sink 过 guard/协议转换。
package app

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
)

// pipeAnthropicStream Anthropic SSE → 客户端协议（chat / responses / anthropic）
func pipeAnthropicStream(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser,
	modelHint string, isResponses, isAnthropic bool, out StreamOutcome, guard *StreamGuard) StreamOutcome {
	conv := NewAnthropicChatStreamConverter(modelHint)
	sink := newPrivateStreamSink(w, flusher, isResponses, isAnthropic, modelHint, &out, guard)
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		if s := conv.Feed(sc.Text() + "\n"); s != "" {
			if sink.emit(s) {
				return out
			}
		}
		if conv.SSEError() != "" {
			break
		}
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			out.ClientAborted = true
		} else {
			out.Err = err
		}
	}
	if msg := conv.SSEError(); msg != "" {
		out.ErrMsg = msg
		return out
	}
	sink.finish(conv.Finish())
	sink.applyUsage(conv.Usage(), conv.FinishReason())
	return out
}
