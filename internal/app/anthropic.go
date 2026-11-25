// Anthropic 协议转换（chat ⇄ anthropic）。
//
// 严格对齐 PHP common/anthropic-upstream.php：
//   - system/developer 合并进顶层 system
//   - tool 结果并入同一条 user 消息（Anthropic 要求 tool_result 在 user 侧）
//   - assistant 的 reasoning_content → thinking 块
//   - 空 content 补一个空格（Anthropic 拒绝空内容）
//   - tools 的 input_schema 必填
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
