// 本文件由 response.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"context"
	"errors"
	"io"
	"net/http"
)

// pipeGeminiStream Gemini Code Assist SSE → OpenAI chat SSE（按原始块读取）
func pipeGeminiStream(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, modelHint string, out StreamOutcome) StreamOutcome {
	conv := NewGeminiStreamConverter(modelHint)
	buf := make([]byte, 32*1024)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if s := conv.Feed(string(buf[:n])); s != "" {
				_, _ = io.WriteString(w, s)
				flusher.Flush()
				out.WroteAny = true
			}
			if conv.SSEError() != "" {
				break
			}
		}
		if err != nil {
			// 客户端断开导致的 context.Canceled 不算上游失败（同 response_part2）
			if err != io.EOF && !errors.Is(err, context.Canceled) {
				out.Err = err
			}
			break
		}
	}
	if conv.SSEError() != "" {
		out.ErrMsg = conv.SSEError()
		return out
	}
	if fin := conv.Finish(); fin != "" {
		_, _ = io.WriteString(w, fin)
		flusher.Flush()
		out.WroteAny = true
	}
	return out
}
