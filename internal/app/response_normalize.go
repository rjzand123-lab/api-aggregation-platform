// 非流式响应的归一（把「恒 SSE / 私有信封」上游的响应体压成标准 completion）。
// 线上输出路径与「单行可用性测试」共用这一份逻辑；先按协议做专用转换，
// 再看内容是否像 SSE（含心跳注释），都不匹配则原样返回。
package app

import (
	"encoding/json"
	"strings"
)

// NormalizeNonStream 把非流式响应体归一成标准 completion。
// 顺序：协议专用转换 → 通用 SSE 检测聚合 → 原样返回。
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
	case "anthropic":
		// Anthropic message 响应 → chat completion（A4 非流式分支）
		return AnthropicCompletionToChat(body, model)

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

// LooksLikeSSE 判断响应体是否是 SSE 文本：出现 data: 行或 : 注释行即认为
// 是 SSE；首字符为 { 或 [ 的 JSON 直接排除。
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
