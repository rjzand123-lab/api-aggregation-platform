// Anthropic 协议转换（chat ⇄ anthropic）。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"encoding/json"
	"fmt"
)

// AnthropicVersion 上游 API 版本
const AnthropicVersion = "2023-06-01"

// AnthropicUpstreamHeaders 构造 Anthropic 上游请求头
func AnthropicUpstreamHeaders(upstreamKey string) []HeaderKV {
	return []HeaderKV{
		{"Content-Type", "application/json"},
		{"x-api-key", upstreamKey},
		{"anthropic-version", AnthropicVersion},
		{"User-Agent", "api-gateway/1.0"},
	}
}

// AnthropicTextOf 从 content（字符串或块数组）提取纯文本
func AnthropicTextOf(content any) string {
	switch c := content.(type) {
	case nil:
		return "" // PHP: (string)null = ""，绝不能被 fmt.Sprint 变成 "<nil>"
	case string:
		return c
	case []any:
		var out string
		for _, b := range c {
			if m, ok := b.(map[string]any); ok {
				if t, _ := m["text"].(string); t != "" {
					out += t
				}
			}
		}
		return out
	}
	if content == nil {
		return ""
	}
	return fmt.Sprint(content)
}

// chatToolCallsToAnthropic chat tool_calls → anthropic tool_use 块
func chatToolCallsToAnthropic(toolCalls []any) []any {
	blocks := make([]any, 0, len(toolCalls))
	for _, tc := range toolCalls {
		m, ok := tc.(map[string]any)
		if !ok {
			continue
		}
		fn, _ := m["function"].(map[string]any)
		name, _ := fn["name"].(string)
		argsRaw, _ := fn["arguments"].(string)
		var input any = map[string]any{}
		if argsRaw != "" {
			if err := json.Unmarshal([]byte(argsRaw), &input); err != nil {
				input = map[string]any{}
			}
		}
		blocks = append(blocks, map[string]any{
			"type":  "tool_use",
			"id":    strOf(m, "id"),
			"name":  name,
			"input": input,
		})
	}
	return blocks
}

// chatMessageToAnthropic 单条消息转换
// 返回 {"system": "..."} / {"tool_result": {...}} / {"message": {...}} 三者之一
func chatMessageToAnthropic(m map[string]any) map[string]any {
	role, _ := m["role"].(string)
	if role == "" {
		role = "user"
	}
	content := m["content"]

	if role == "system" || role == "developer" {
		return map[string]any{"system": AnthropicTextOf(content)}
	}
	if role == "tool" {
		return map[string]any{"tool_result": map[string]any{
			"type":        "tool_result",
			"tool_use_id": strOf(m, "tool_call_id"),
			"content":     AnthropicTextOf(content),
		}}
	}

	blocks := []any{}
	if role == "assistant" {
		if reasoning, _ := m["reasoning_content"].(string); reasoning != "" {
			blocks = append(blocks, map[string]any{"type": "thinking", "thinking": reasoning})
		}
	}
	if text := AnthropicTextOf(content); text != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}
	if tc, ok := m["tool_calls"].([]any); ok {
		blocks = append(blocks, chatToolCallsToAnthropic(tc)...)
	}
	if len(blocks) == 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": " "})
	}
	outRole := "user"
	if role == "assistant" {
		outRole = "assistant"
	}
	return map[string]any{"message": map[string]any{"role": outRole, "content": blocks}}
}

// ChatMessagesToAnthropic 消息数组转换；连续 tool 结果并入同一条 user 消息
func ChatMessagesToAnthropic(messages []any) (string, []any) {
	system := ""
	out := []any{}
	for _, raw := range messages {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		r := chatMessageToAnthropic(m)
		if s, ok := r["system"].(string); ok {
			if system == "" {
				system = s
			} else {
				system += "\n" + s
			}
			continue
		}
		if tr, ok := r["tool_result"]; ok {
			// 并入上一条 user 消息
			if n := len(out); n > 0 {
				last := out[n-1].(map[string]any)
				if last["role"] == "user" {
					if arr, ok := last["content"].([]any); ok {
						last["content"] = append(arr, tr)
						continue
					}
				}
			}
			out = append(out, map[string]any{"role": "user", "content": []any{tr}})
			continue
		}
		if msg, ok := r["message"]; ok {
			out = append(out, msg)
		}
	}
	return trimSpace(system), out
}

// ---- 合并自 anthropic_part2.go ----

// 本文件由 anthropic.go 按职责拆分而来（原文件超 200 行硬上限）。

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
	// 思考参数：统一走 ParseThinkingSpec → RenderThinking（Anthropic 协议）。
	//
	// 客户端可能只带 reasoning_effort / thinking_budget 而不带 thinking；
	// 早先这里完全没搬思考字段，上游收不到强度只能按默认深度思考。
	// 关闭时不输出 thinking 字段（Anthropic 省略即关闭），并清掉可能残留的字段。
	spec := ParseThinkingSpec(chat, ThinkingPolicy{}, ModelCaps{
		SupportsThinking: true,
		CanDisable:       true,
		Protocol:         ProtocolAnthropicThinkingBudget,
		Known:            true,
	})
	if fields, _, err := RenderThinking(spec, ModelCaps{Protocol: ProtocolAnthropicThinkingBudget}); err == nil {
		clearThinkFields(body)
		for k, v := range fields {
			body[k] = v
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
