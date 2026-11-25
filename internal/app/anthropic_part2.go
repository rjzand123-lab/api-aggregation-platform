// 本文件由 anthropic.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"fmt"
)

// chatToolsToAnthropic chat tools → anthropic tools（input_schema 必填）
func chatToolsToAnthropic(tools []any) []any {
	normalized := NormalizeTools(tools)
	out := make([]any, 0, len(normalized))
	for _, t := range normalized {
		m, _ := t.(map[string]any)
		fn, _ := m["function"].(map[string]any)
		params, _ := fn["parameters"].(map[string]any)
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		} else if _, ok := params["type"]; !ok {
			merged := map[string]any{"type": "object", "properties": map[string]any{}}
			for k, v := range params {
				merged[k] = v
			}
			params = merged
		}
		out = append(out, map[string]any{
			"name":         strOf(fn, "name"),
			"description":  strOf(fn, "description"),
			"input_schema": params,
		})
	}
	return out
}

// chatToolChoiceToAnthropic chat tool_choice → anthropic tool_choice
func chatToolChoiceToAnthropic(tc any) map[string]any {
	if s, ok := tc.(string); ok {
		switch s {
		case "none":
			return map[string]any{"type": "none"}
		case "required":
			return map[string]any{"type": "any"}
		default:
			return map[string]any{"type": "auto"}
		}
	}
	if m, ok := tc.(map[string]any); ok {
		if t, _ := m["type"].(string); t == "function" {
			fn, _ := m["function"].(map[string]any)
			return map[string]any{"type": "tool", "name": strOf(fn, "name")}
		}
	}
	return nil
}

// ChatRequestToAnthropic OpenAI chat 请求 → Anthropic messages 请求
func ChatRequestToAnthropic(chat map[string]any) map[string]any {
	msgs, _ := chat["messages"].([]any)
	system, converted := ChatMessagesToAnthropic(msgs)

	maxTokens := 4096
	if v, ok := chat["max_tokens"]; ok && v != nil {
		maxTokens = intOf(chat, "max_tokens")
	} else if v, ok := chat["max_completion_tokens"]; ok && v != nil {
		maxTokens = intOf(chat, "max_completion_tokens")
	}

	body := map[string]any{
		"model":      strOf(chat, "model"),
		"max_tokens": maxTokens,
		"messages":   converted,
	}
	if system != "" {
		body["system"] = system
	}
	if b, ok := chat["stream"]; ok && b != nil {
		if bb, ok := b.(bool); ok && bb {
			body["stream"] = true
		}
	}
	for _, k := range []string{"temperature", "top_p"} {
		if v, ok := chat[k]; ok && v != nil {
			if f, ok := toFloat(v); ok {
				body[k] = f
			}
		}
	}
	if stop, ok := chat["stop"].([]any); ok {
		arr := make([]string, 0, len(stop))
		for _, s := range stop {
			arr = append(arr, fmt.Sprint(s))
		}
		body["stop_sequences"] = arr
	}
	if tools, ok := chat["tools"].([]any); ok && len(tools) > 0 {
		body["tools"] = chatToolsToAnthropic(tools)
		if tc := chatToolChoiceToAnthropic(chat["tool_choice"]); tc != nil {
			body["tool_choice"] = tc
		}
	}
	return body
}

// trimSpace trim（对应 PHP trim）
func trimSpace(s string) string {
	start := 0
	end := len(s)
	for start < end && isSpaceByte(s[start]) {
		start++
	}
	for end > start && isSpaceByte(s[end-1]) {
		end--
	}
	return s[start:end]
}

func isSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}
