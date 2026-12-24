// 私有 SSE 协议的分派（qoder / gemini-cli / doubao）；帧边界跨行，
// 需在 pipeStream 入口接管整个读取循环（从 response_part2.go 拆出）。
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

// ResponseSideUnsupported 报告「本版本没有该协议的响应侧转换」的渠道。
// kiro 请求侧可建但响应侧无分支：选源阶段跳过、入口兜 501，避免伪成功。
func ResponseSideUnsupported(protocol string) bool {
	switch lowerTrim(protocol) {
	case "kiro":
		return true
	}
	return false
}

// ResponseSideUnsupportedMessage 该渠道被拒绝时给调用方的可读文案
//
// 只提协议名（那是调用方自己的渠道类型），不提源名/源 id/上游真名。
func ResponseSideUnsupportedMessage(protocol string) string {
	return "该模型当前落在「" + lowerTrim(protocol) + "」渠道，网关本版本尚未实现该渠道的响应侧协议转换，" +
		"已直接拒绝而不是返回空回复。请改用其它模型；渠道归属请管理员在「反代渠道」页核对"
}
