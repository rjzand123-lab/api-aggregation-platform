// 私有 SSE 协议的分派（qoder / gemini-cli / doubao / anthropic）。
//
// 这些协议不能走按行 Scanner：Gemini CLI 的帧边界跨行，豆包是「id:/event:/data:」三行帧而非标准 SSE。
// 因此它们必须在 pipeStream 入口就接管整个读取循环。
// 从 response_part2.go 拆出（该文件已超 200 行目标线）。
package app

import (
	"io"
	"net/http"

	"aiapigo/internal/proto"
)

// pipeSpecialProto 若 proto 属于私有协议，由对应实现接管并返回 done=true
func pipeSpecialProto(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser,
	proto, modelHint string, isResponses, isAnthropic bool, out StreamOutcome, guard *StreamGuard) (StreamOutcome, bool) {
	switch proto {
	case "qoder":
		return pipeQoderStream(w, flusher, body, isResponses, isAnthropic, modelHint, out, guard), true
	case "gemini-cli":
		return pipeGeminiStream(w, flusher, body, isResponses, isAnthropic, modelHint, out, guard), true
	case "doubao":
		return pipeDoubaoStream(w, flusher, body, isResponses, isAnthropic, modelHint, out, guard), true
	case "anthropic":
		return pipeAnthropicStream(w, flusher, body, modelHint, isResponses, isAnthropic, out, guard), true
	}
	return out, false
}

// ResponseSideUnsupported 报告「本版本没有该协议的响应侧转换」的渠道。
// 请求侧能建但响应侧无分支的协议（如 kiro）选源阶段直接跳过、入口兜 501，
// 宁可明确报错也不给伪成功。
func ResponseSideUnsupported(protocol string) bool {
	return proto.ResponseSideUnsupported(protocol)
}

// ResponseSideUnsupportedMessage 该渠道被拒绝时给调用方的可读文案
//
// 只提协议名（那是调用方自己的渠道类型），不提源名/源 id/上游真名。
func ResponseSideUnsupportedMessage(protocol string) string {
	return "该模型当前落在「" + lowerTrim(protocol) + "」渠道，网关本版本尚未实现该渠道的响应侧协议转换，" +
		"已直接拒绝而不是返回空回复。请改用其它模型；渠道归属请管理员在「反代渠道」页核对"
}
