// Anthropic 上游响应侧非流式转换：Anthropic message → OpenAI chat completion（修复 A4）。
package app

import (
	"encoding/json"
)

// AnthropicCompletionToChat 把 Anthropic message 响应体转成 chat.completion JSON
//
// 非 Anthropic 形状（缺 content）或错误信封（带 error）原样返回，由上层收敛。
func AnthropicCompletionToChat(body []byte, model string) []byte {
	var j map[string]any
	if json.Unmarshal(body, &j) != nil || j == nil {
		return body
	}
	if _, hasErr := j["error"]; hasErr {
		return body
	}
	if _, hasChoices := j["choices"]; hasChoices {
		return body
	}
	content, ok := j["content"].([]any)
	if !ok {
		return body
	}
	msg := map[string]any{"role": "assistant", "content": ""}
	var text string
	var calls []any
	for _, raw := range content {
		b, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		switch strOf(b, "type") {
		case "text":
			text += strOf(b, "text")
		case "thinking":
			// Anthropic 的 thinking 文本回灌到 chat 的 reasoning_content
			if th := strOf(b, "thinking"); th != "" {
				msg["reasoning_content"] = strOf(msg, "reasoning_content") + th
			}
		case "tool_use":
			calls = append(calls, anthropicToolUseToCall(b))
		}
	}
	msg["content"] = text
	if len(calls) > 0 {
		msg["tool_calls"] = calls
	}
	id := strOf(j, "id")
	if id == "" {
		id = "chatcmpl-" + randomHex(16)
	}
	if model == "" {
		model = strOf(j, "model")
	}
	out := map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": nowMs() / 1000,
		"model":   model,
		"choices": []any{map[string]any{
			"index":         0,
			"message":       msg,
			"finish_reason": AnthropicStopToChat(strOf(j, "stop_reason")),
		}},
	}
	if u, ok := j["usage"].(map[string]any); ok && len(u) > 0 {
		out["usage"] = anthropicUsageToChat(u)
	}
	b, err := json.Marshal(out)
	if err != nil {
		return body
	}
	return b
}

// anthropicUsageToChat Anthropic usage（input/output_tokens）→ OpenAI usage
func anthropicUsageToChat(u map[string]any) map[string]any {
	in := firstInt(u, "input_tokens")
	out := firstInt(u, "output_tokens")
	m := map[string]any{
		"prompt_tokens":     in,
		"completion_tokens": out,
		"total_tokens":      in + out,
	}
	if cr := firstInt(u, "cache_read_input_tokens"); cr > 0 {
		m["prompt_tokens_details"] = map[string]any{"cached_tokens": cr}
	}
	return m
}

// AnthropicStopToChat Anthropic stop_reason → OpenAI finish_reason
func AnthropicStopToChat(stop string) string {
	switch stop {
	case "max_tokens", "model_context_window_exceeded":
		return "length"
	case "tool_use":
		return "tool_calls"
	case "refusal":
		return "content_filter"
	default:
		return "stop"
	}
}
