// 非流式响应的协议归一（把「恒 SSE / 私有信封」上游的响应体压成标准 completion）。
//
// 为什么放在 app 包（2026-11-26 从 internal/httpsrv/chat_write.go 下沉）：
// 线上输出路径（chatWriteOnce）与「单行可用性测试」（source_test_pipeline.go）
// 必须用**同一份**归一逻辑。此前测试自己解析 JSON，遇到 Trae/Qoder 这类
// 「即使 stream=false 也回 SSE」的上游一律判「响应不是 JSON」，
// 表现为「线上能用、测试说不可用」——归一逻辑复制一份就必然再次分叉。
//
// 关联：internal/httpsrv/chat_write.go（线上输出路径调用方）、
// internal/app/source_test_pipeline.go（测试路径调用方）。
package app

import "encoding/json"

// NormalizeNonStream 把非流式响应体归一成标准 completion
//
// protocol 取源记录里的 protocol 字段（大小写不敏感），未知协议原样返回。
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
	return body
}
