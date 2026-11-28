// 非流式响应的归一（把「恒 SSE / 私有信封」上游的响应体压成标准 completion）。
//
// 为什么放在 app 包（2026-11-26 从 internal/httpsrv/chat_write.go 下沉）：
// 线上输出路径（chatWriteOnce）与「单行可用性测试」（source_test_pipeline.go）
// 必须用**同一份**归一逻辑。此前测试自己解析 JSON，遇到 Trae/Qoder 这类
// 「即使 stream=false 也回 SSE」的上游一律判「响应不是 JSON」，
// 表现为「线上能用、测试说不可用」——归一逻辑复制一份就必然再次分叉。
//
// 2026-11-26 二次修复：此前只按**协议名**分派，于是 openai 协议的源
// 若上游返回 SSE（实测日日新/Agnes 这类网关在 stream=false 时仍回 SSE），
// 会被原样透传给客户端，手机端 App 拿到 `: heartbeat\ndata: {...}`
// 后 JSON.parse 失败：
//
//	Unexpected JSON token at offset 0: ... unexpected colon ':' at path: $
//	JSON input: : heartbeat
//
// 现在改为**先看内容、再按协议兜底**：只要响应体像 SSE，就一律聚合。
// 这样无论哪个协议、哪个上游、有没有心跳注释，非流式客户端都只会拿到
// 一个合法的 chat.completion JSON。
//
// 关联：internal/httpsrv/chat_write.go（线上输出路径调用方）、
// internal/app/source_test_pipeline.go（测试路径调用方）。
package app

import (
	"encoding/json"
	"strings"
)

// NormalizeNonStream 把非流式响应体归一成标准 completion
//
// 顺序很重要：
//  1. 先按协议做**专用**转换（Trae/Qoder 的私有帧只有各自的聚合器认）
//  2. 再按内容做**通用**检测（任何像 SSE 的响应都聚合，含心跳注释）
//  3. 都不匹配则原样返回（已是合法 JSON 的普通响应）
//
// protocol 取源记录里的 protocol 字段（大小写不敏感）。
func (a *App) NormalizeNonStream(body []byte, protocol, model string) []byte {
	switch lowerTrim(protocol) {
	case "trae":
		// Trae 私有事件流：event:progress_notice / event:metadata ...
		return TraeCompletionFromSSE(string(body), model)
	case "qoder":
		// Qoder 即使 stream=false 也回 SSE 信封
		return []byte(QoderCompletionFromSSE(string(body)))
	case "gemini-cli":
		// Code Assist 非流式回单个 JSON（包在 response 信封里）
		return []byte(GeminiCompletionFromJSON(string(body), model))
	case "doubao":
		// 豆包上游恒为「id:/event:/data:」三行帧，通用 SSE 聚合器认不出来
		// （它只找 data: 行会聚出空内容），必须走专用聚合。
		if agg := DoubaoCompletionFromFrames(string(body), model); agg != nil {
			return agg
		}
		return body

	case "iflow":
		// iFlow 无效 Key 实测回 HTTP 200 + 应用层错误信封；归一成 OpenAI error，
		// 避免客户端把 {"status":"434","msg":"..."} 当成正常 completion。
		if msg := IFlowAppError(string(body)); msg != "" {
			if b, err := json.Marshal(map[string]any{
				"error": map[string]any{"message": msg, "type": "iflow_error"},
			}); err == nil {
				return b
			}
		}
	}

	// 通用兜底：响应体是 SSE 就聚合。
	//
	// 这一层不依赖协议名，覆盖「openai 协议的上游却回 SSE」这类情况
	// （实测日日新 sensenova / Agnes 均如此）。判断依据是 SSE 的结构特征：
	// 出现 `data:` 行，或出现 `:` 开头的注释行（心跳）。
	if LooksLikeSSE(body) {
		if agg := AggregateChatSSE(string(body), model); agg != nil {
			return agg
		}
	}
	return body
}

// LooksLikeSSE 判断响应体是否是 SSE 文本
//
// 只要出现 `data:` 前缀行或 `:` 开头的注释行（如 `: heartbeat`）就认为
// 是 SSE。**不能只看开头**：实测上游会先发心跳注释再发数据，
// 而心跳注释恰恰是手机端解析失败的元凶。
//
// 排除明显是 JSON 的情况（首字符 `{`/`[`）：合法 JSON 里也可能出现
// 字符串 "data:"，但那种情况首字符一定不是 `:` 或 `d`。
func LooksLikeSSE(body []byte) bool {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return false
	}
	// 以 { 或 [ 开头 → 是 JSON，不是 SSE
	if trimmed[0] == '{' || trimmed[0] == '[' {
		return false
	}
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "data:") {
			return true
		}
		// 心跳注释行：`: heartbeat` / `:keep-alive`
		if strings.HasPrefix(line, ":") {
			return true
		}
	}
	return false
}
