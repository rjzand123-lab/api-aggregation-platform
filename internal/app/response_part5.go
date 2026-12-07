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
	// 与 pipeStream 共用同一个写入口（见 stream_overdraft_write.go）：
	// 响应头在首字节才发，空流时一个字节都不发，httpsrv 才能用真实 502 收尾。
	sw := newStreamWriter(w, flusher, nil, nil, &out, nil)
	buf := make([]byte, 32*1024)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if s := conv.Feed(string(buf[:n])); s != "" {
				out.ContentSeen = true
				sw.write(s)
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
		// 空流时收尾帧同样不写：sw.write 按 ContentSeen 拦截（Gemini 的
		// Finish() 无条件下发末帧，不拦就是「200 + 只有收尾帧的空流」）。
		sw.write(fin)
	}
	return out
}
