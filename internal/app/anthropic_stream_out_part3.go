// 本文件由 anthropic_stream_out.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

// AnthropicStopReason chat finish_reason → Anthropic stop_reason
//
// 对应 PHP anthropic_stop_reason()：未知值一律 end_turn（不能让客户端看到 null）。
func AnthropicStopReason(finish string) string {
	switch finish {
	case "tool_calls", "function_call":
		return "tool_use"
	case "length":
		return "max_tokens"
	default:
		return "end_turn"
	}
}
