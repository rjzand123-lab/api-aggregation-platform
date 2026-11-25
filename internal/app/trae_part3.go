// 本文件由 trae.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"strings"
)

// traeToolParameters tool.parameters → Trae 要求的 JSON 字符串（空 schema 一律 "{}"）
func traeToolParameters(p any) string {
	if s, ok := p.(string); ok {
		if strings.TrimSpace(s) == "" {
			return "{}"
		}
		return s
	}
	m, ok := p.(map[string]any)
	if !ok || len(m) == 0 {
		return "{}"
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// traeMessages OpenAI chat messages → Trae messages
func traeMessages(messages []any) []any {
	out := make([]any, 0, len(messages))
	for _, raw := range messages {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role, _ := m["role"].(string)
		mm := copyMap(m)
		if role == "assistant" {
			hasContent := false
			if c, ok := mm["content"]; ok && c != nil {
				if s, ok := c.(string); ok {
					hasContent = s != ""
				} else {
					hasContent = true
				}
			}
			_, hasTools := mm["tool_calls"]
			if !hasContent && !hasTools {
				continue
			}
			delete(mm, "reasoning_content") // 上游不认这个字段
		}
		// tool_calls 内字段名必须是 function_call
		if tcs, ok := mm["tool_calls"].([]any); ok && len(tcs) > 0 {
			calls := make([]any, 0, len(tcs))
			for _, tc := range tcs {
				cm, ok := tc.(map[string]any)
				if !ok {
					continue
				}
				var fn map[string]any
				if v, ok := cm["function"].(map[string]any); ok {
					fn = v
				} else if v, ok := cm["function_call"].(map[string]any); ok {
					fn = v
				}
				if fn == nil {
					continue
				}
				call := copyMap(cm)
				delete(call, "function")
				delete(call, "function_call")
				call["function_call"] = map[string]any{
					"name":      strOf(fn, "name"),
					"arguments": strOf(fn, "arguments"),
				}
				calls = append(calls, call)
			}
			mm["tool_calls"] = calls
		}
		// content 必须是内容块数组
		switch c := mm["content"].(type) {
		case string:
			if c == "" {
				mm["content"] = []any{}
			} else {
				mm["content"] = []any{map[string]any{"type": "text", "text": c}}
			}
		case nil:
			if role == "assistant" {
				mm["content"] = []any{}
			}
		}
		out = append(out, mm)
	}
	return out
}
