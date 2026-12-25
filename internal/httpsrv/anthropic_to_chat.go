// Anthropic messages 请求 → chat 形状的转换（从 chat_part4.go 按职责拆出）。
package httpsrv

import (
	"aiapigo/internal/app"
)

// AnthropicToChat Anthropic messages 请求 → chat 形状。
// 补全了 tools / tool_choice / tool_use / tool_result 与 thinking 转换；
// 细节见 app/anthropic_request_in.go。
func AnthropicToChat(body map[string]any) map[string]any {
	// 同名字段直接搬（stop_sequences → stop 是唯一的改名，单独处理）
	out := map[string]any{}
	for _, k := range []string{"model", "stream", "max_tokens", "temperature", "top_p"} {
		if v, ok := body[k]; ok {
			out[k] = v
		}
	}
	if v, ok := body["stop_sequences"]; ok {
		out["stop"] = v
	}
	// 工具定义：input_schema → parameters
	if tools, ok := body["tools"].([]any); ok && len(tools) > 0 {
		if conv := app.AnthropicToolsToChat(tools); len(conv) > 0 {
			out["tools"] = conv
			if tc := app.AnthropicToolChoiceToChat(body["tool_choice"]); tc != nil {
				out["tool_choice"] = tc
			}
		}
	}
	// 思考控制：Anthropic 的 thinking.budget_tokens 在 chat 侧是 reasoning_effort
	// 的语义来源之一，这里只做开关透传（强度归一由 AdaptFields 负责）。
	if th, ok := body["thinking"].(map[string]any); ok {
		out["thinking"] = th
	}

	out["messages"] = anthropicMessagesToChat(body)
	return out
}

// anthropicMessagesToChat Anthropic messages → chat messages。
// text→正文、tool_use→assistant.tool_calls、tool_result→独立 role=tool 消息；
// 只有 tool_result 的 user 消息不保留（空消息会被上游 400 拒绝）。
func anthropicMessagesToChat(body map[string]any) []any {
	msgs := make([]any, 0, 8)
	if sys := app.AnthropicSystemText(body["system"]); sys != "" {
		msgs = append(msgs, map[string]any{"role": "system", "content": sys})
	}
	arr, ok := body["messages"].([]any)
	if !ok {
		return msgs
	}
	for _, m := range arr {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		role, _ := mm["role"].(string)
		text, thinking, calls, results := app.AnthropicContentToChatEx(mm["content"])
		msg := map[string]any{"role": role, "content": text}
		if role == "assistant" && thinking != "" {
			msg["reasoning_content"] = thinking
		}
		if len(calls) > 0 {
			msg["tool_calls"] = calls
		}
		if text != "" || len(calls) > 0 {
			msgs = append(msgs, msg)
		}
		for _, r := range results {
			rm, _ := r.(map[string]any)
			id, _ := rm["tool_use_id"].(string)
			body, _ := rm["content"].(string)
			msgs = append(msgs, map[string]any{
				"role":         "tool",
				"tool_call_id": id,
				"content":      body,
			})
		}
	}
	return msgs
}
