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

// ResponseSideUnsupported 报告「本版本没有该协议的响应侧转换」的渠道
//
// 2026-12-07 修复（审查 06 🔴4）：请求侧 BuildRequest 有 case "kiro"
// （构造 AWS Event Stream 私有 JSON），但本文件与 NormalizeNonStream 都
// **没有 kiro 分支**，于是：
//   - 流式：二进制帧不是 data: 行，被 pipeStream 逐行丢弃 → 客户端拿到
//     200 + 空流 + 正常 [DONE]，与 streamfail.go 描述的伪成功同型；
//   - 非流式：WriteChatResponse 的 default 分支把二进制原样吐回去。
//
// 也就是说「源能建、能选、能发请求、却永远拿不到结果」。本版本不再假装
// 支持：选源阶段直接跳过这类源（SourceCandidates），入口再兜一层 501，
// 宁可明确报错也不给伪成功。
//
// 真要支持时的做法：在 pipeSpecialProto 与 NormalizeNonStream 补 kiro 分支，
// 曾经有一套 KiroStreamConverter / KiroCompletionFromEvents 可用，但它从未接线、
// 且带已知越界（KiroToolSlotIndex 按值传 slice），2026-12-07 随「响应侧明确不支持」
// 一并删除——留着只会让人以为「接上就能用」。
// （internal/app/kiro_stream*.go，当前无调用方，文件头已标「待删」）。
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
