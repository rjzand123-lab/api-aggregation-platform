// Anthropic 入向请求 → chat 形状（补全 tools、tool_use/tool_result 与 thinking）。
// 与出向 ChatRequestToAnthropic 必须对称；旧实现缺 tools 与工具块转换，
// 是「OpenAI 接口正常、Anthropic 接口用不了」的根因。
package app

import (
	"encoding/json"
)

// anthropicToolUseToCall Anthropic tool_use 块 → chat tool_calls 的一项
func anthropicToolUseToCall(b map[string]any) map[string]any {
	// input 是结构化对象，chat 侧要的是字符串化的 JSON
	args := "{}"
	if in, ok := b["input"]; ok && in != nil {
		if raw, err := json.Marshal(in); err == nil {
			args = string(raw)
		}
	}
	return map[string]any{
		"id":   strOf(b, "id"),
		"type": "function",
		"function": map[string]any{
			"name":      strOf(b, "name"),
			"arguments": args,
		},
	}
}

// AnthropicContentToChatEx 转 content → (正文, 思考文本, tool_calls, tool_results)。
// 比旧接口多返回 thinking 文本：保留历史思考链供诊断，由调用方在
// assistant 消息写 reasoning_content，不污染正文。
func AnthropicContentToChatEx(content any) (string, string, []any, []any) {
	if s, ok := content.(string); ok {
		return s, "", nil, nil
	}
	blocks, ok := content.([]any)
	if !ok {
		return AnthropicTextOf(content), "", nil, nil
	}
	text := ""
	thinking := ""
	calls := make([]any, 0, 2)
	results := make([]any, 0, 2)
	for _, raw := range blocks {
		b, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		switch strOf(b, "type") {
		case "text":
			text += strOf(b, "text")
		case "thinking":
			// thinking 块：{type:"thinking", thinking:"..."}
			// 提取思考文本单独返回，不进正文
			thinking += strOf(b, "thinking")
		case "tool_use":
			calls = append(calls, anthropicToolUseToCall(b))
		case "tool_result":
			// 工具输出可能是字符串或块数组，统一取纯文本
			results = append(results, map[string]any{
				"tool_use_id": strOf(b, "tool_use_id"),
				"content":     AnthropicTextOf(b["content"]),
				"is_error":    b["is_error"] == true,
			})
		}
	}
	return text, thinking, calls, results
}

// AnthropicContentToChat 旧接口保留：thinking 文本丢弃（委托 Ex）
func AnthropicContentToChat(content any) (string, []any, []any) {
	text, _, calls, results := AnthropicContentToChatEx(content)
	return text, calls, results
}

// AnthropicToolsToChat Anthropic tools → chat tools（input_schema → parameters）
//
// 字段名不同：Anthropic 用 input_schema，OpenAI 用 parameters。
// 不转换会让上游按「没有参数」处理，模型即便调用也传不出参数。
func AnthropicToolsToChat(tools []any) []any {
	out := make([]any, 0, len(tools))
	for _, raw := range tools {
		t, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		name := strOf(t, "name")
		if name == "" {
			continue
		}
		params := t["input_schema"]
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        name,
				"description": strOf(t, "description"),
				"parameters":  params,
			},
		})
	}
	return out
}

// AnthropicToolChoiceToChat Anthropic tool_choice → chat tool_choice
// （auto→auto、any→required、none→none、tool→function）。
func AnthropicToolChoiceToChat(tc any) any {
	m, ok := tc.(map[string]any)
	if !ok {
		if s, ok := tc.(string); ok && s != "" {
			return s
		}
		return nil
	}
	switch strOf(m, "type") {
	case "any":
		return "required"
	case "none":
		return "none"
	case "auto":
		return "auto"
	case "tool":
		name := strOf(m, "name")
		if name == "" {
			return nil
		}
		return map[string]any{
			"type":     "function",
			"function": map[string]any{"name": name},
		}
	}
	return nil
}
