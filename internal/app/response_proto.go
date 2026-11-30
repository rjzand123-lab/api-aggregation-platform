// 私有 SSE 协议的分派（qoder / gemini-cli / doubao）。
//
// 这些协议不能走按行 Scanner：Qoder 与 Gemini CLI 的帧边界跨行（Qoder 还在
// data 里套一层字符串信封），豆包是「id:/event:/data:」三行帧而非标准 SSE。
// 因此它们必须在 pipeStream 入口就接管整个读取循环。
// 从 response_part2.go 拆出（该文件已超 200 行目标线）。
package app

import (
	"io"
	"net/http"
)

// pipeSpecialProto 若 proto 属于私有协议，由对应实现接管并返回 done=true
func pipeSpecialProto(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser,
	proto, modelHint string, isResponses, isAnthropic bool, out StreamOutcome) (StreamOutcome, bool) {
	switch proto {
	case "qoder":
		return pipeQoderStream(w, flusher, body, out), true
	case "gemini-cli":
		return pipeGeminiStream(w, flusher, body, modelHint, out), true
	case "doubao":
		return pipeDoubaoStream(w, flusher, body, isResponses, isAnthropic, modelHint, out), true
	}
	return out, false
}
