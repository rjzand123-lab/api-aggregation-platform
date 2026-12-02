// OpenAI Responses 协议 → chat 请求转换。
//
// 对齐 PHP common/responses-request.php：
//   - input 可以是字符串（单条 user 消息）或数组（消息/内容块）
//   - 内容块数组要拼成文本（part.text）
//   - developer 角色降级为 system
//   - 空 assistant 消息丢弃
//   - max_output_tokens → max_tokens
//   - function_call / function_call_output 转成 tool_calls / tool（agent 历史不能丢）
//
// 这是之前被「已实现」标签掩盖的缺陷：Responses API 用 input 字段，
// 而 chats 链路只校验 messages，导致 /v1/responses 一直 400。
package app

import "strings"

// ResponsesInputToMessages 把 Responses 的 input 转成 chat messages
func ResponsesInputToMessages(input any) []any {
	messages := make([]any, 0, 4)

	switch v := input.(type) {
	case string:
		if v != "" {
			messages = append(messages, map[string]any{"role": "user", "content": v})
		}
	case []any:
		// 当前正在累积的 assistant 消息（function_call 追加到它的 tool_calls）。
		// 遇到 function_call_output 或新的非 function_call 项时先 flush。
		var curAssistant map[string]any
		flush := func() {
			if curAssistant != nil {
				messages = append(messages, curAssistant)
				curAssistant = nil
			}
		}
		for _, item := range v {
			switch it := item.(type) {
			case string:
				if it != "" {
					flush()
					messages = append(messages, map[string]any{"role": "user", "content": it})
				}
			case map[string]any:
				itemType, _ := it["type"].(string)
				switch itemType {
				case "function_call":
					// 转成 assistant.tool_calls 的一项，追加到当前 assistant
					tc := map[string]any{
						"id":   strOf(it, "call_id"),
						"type": "function",
						"function": map[string]any{
							"name":      strOf(it, "name"),
							"arguments": strOf(it, "arguments"),
						},
					}
					if curAssistant == nil {
						curAssistant = map[string]any{"role": "assistant", "content": ""}
					}
					calls, _ := curAssistant["tool_calls"].([]any)
					curAssistant["tool_calls"] = append(calls, tc)
				case "function_call_output":
					// 先把累积的 assistant（带 tool_calls）落盘，再写 tool 结果
					flush()
					messages = append(messages, map[string]any{
						"role":         "tool",
						"tool_call_id": strOf(it, "call_id"),
						"content":      strOf(it, "output"),
					})
				default:
					_, hasRole := it["role"]
					// type=message 或（无 type 但有 role）视为一条消息
					if itemType == "message" || (itemType == "" && hasRole) {
						flush()
						role := strOf(it, "role")
						if role == "" {
							role = "user"
						}
						if role == "developer" {
							role = "system"
						}
						content := responsesContentText(it["content"])
						// 空 assistant 消息丢弃（上游会 400）
						if content != "" || role != "assistant" {
							if role == "assistant" {
								curAssistant = map[string]any{"role": role, "content": content}
							} else {
								messages = append(messages, map[string]any{"role": role, "content": content})
							}
						}
					}
					// 其它 type（reasoning 等）：reasoning 是模型产出，
					// 不需要回灌进 chat messages（上游会自己处理），忽略即可。
				}
			}
		}
		flush()
	case map[string]any:
		// 单个消息对象
		role := strOf(v, "role")
		if role == "" {
			role = "user"
		}
		if role == "developer" {
			role = "system"
		}
		content := responsesContentText(v["content"])
		if content != "" || role != "assistant" {
			messages = append(messages, map[string]any{"role": role, "content": content})
		}
	}
	return messages
}

// responsesContentText 把 Responses 消息的 content（字符串或内容块数组）归一成文本
func responsesContentText(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		texts := make([]string, 0, len(c))
		for _, part := range c {
			if pm, ok := part.(map[string]any); ok {
				if t := strOf(pm, "text"); t != "" {
					texts = append(texts, t)
				}
			}
		}
		return strings.Join(texts, "\n")
	}
	return ""
}

// ResponsesToChatRequest Responses 请求体 → chat 请求体
func ResponsesToChatRequest(body map[string]any) map[string]any {
	out := copyMap(body)

	// input → messages
	if msgs := ResponsesInputToMessages(body["input"]); len(msgs) > 0 {
		out["messages"] = msgs
	} else if existing, ok := body["messages"]; ok {
		// 兼容误用 messages 字段的客户端
		out["messages"] = existing
	}

	// instructions → system 消息（前置）
	if instructions := strings.TrimSpace(strOf(body, "instructions")); instructions != "" {
		msgs, _ := out["messages"].([]any)
		out["messages"] = append([]any{
			map[string]any{"role": "system", "content": instructions},
		}, msgs...)
	}

	// 参数透传（max_output_tokens → max_tokens）
	for _, k := range []string{
		"temperature", "top_p", "stream", "tools", "tool_choice", "stop",
		"thinking", "reasoning_effort", "reasoning", "parallel_tool_calls",
		"stream_options", "metadata", "store",
	} {
		if v, ok := body[k]; ok {
			out[k] = v
		}
	}
	if v, ok := body["max_output_tokens"]; ok {
		out["max_tokens"] = v
	} else if v, ok := body["max_completion_tokens"]; ok {
		out["max_tokens"] = v
	}

	// input 字段不再需要
	delete(out, "input")
	delete(out, "instructions")
	return out
}
