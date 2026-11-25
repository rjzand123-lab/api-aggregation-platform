// 本文件由 geminicli_convert.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strings"
)

// GeminiMessagesToContents 整段 messages → {contents, systemInstruction}
//
// 连续同角色合并成一条 content（Gemini 对交替轮次更友好）。
func GeminiMessagesToContents(messages []any) GeminiContents {
	contents := make([]any, 0, len(messages))
	sysParts := make([]any, 0, 2)
	names := map[string]string{}

	for _, raw := range messages {
		msg, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(strOf(msg, "role")))
		if role == "system" || role == "developer" {
			sysParts = append(sysParts, GeminiContentParts(msg["content"])...)
			continue
		}
		var parts []any
		gRole := "user"
		switch role {
		case "tool", "function":
			parts = geminiToolResultParts(msg, names)
			gRole = "user"
		case "assistant", "model":
			parts = append(GeminiContentParts(msg["content"]), geminiToolCallParts(msg, names)...)
			gRole = "model"
		default:
			parts = GeminiContentParts(msg["content"])
			gRole = "user"
		}
		if len(parts) == 0 {
			continue
		}
		last := len(contents) - 1
		if last >= 0 {
			if prev, ok := contents[last].(map[string]any); ok && strOf(prev, "role") == gRole {
				if existing, ok := prev["parts"].([]any); ok {
					prev["parts"] = append(existing, parts...)
					continue
				}
			}
		}
		contents = append(contents, map[string]any{"role": gRole, "parts": parts})
	}

	out := GeminiContents{Contents: contents}
	if len(sysParts) > 0 {
		out.SystemInstruction = map[string]any{"parts": sysParts}
	}
	return out
}

// ---------------------------------------------------------------- 工具声明

// geminicliSchemaAllowed Gemini 只认这 7 个 schema 关键字（参考实现 GEMINI_ALLOWED_KEYS）
func geminicliSchemaAllowed() []string {
	return []string{"type", "description", "properties", "required", "enum", "items", "nullable"}
}

func geminicliAllowed(k string) bool {
	for _, v := range geminicliSchemaAllowed() {
		if v == k {
			return true
		}
	}
	return false
}

// GeminiCleanSchema 清洗 JSON Schema：白名单过滤 + type 大写 + enum 只留字符串 + 数组 type 里的 null
func GeminiCleanSchema(schema any) any {
	m, ok := schema.(map[string]any)
	if !ok {
		if list, ok := schema.([]any); ok {
			out := make([]any, 0, len(list))
			for _, v := range list {
				out = append(out, GeminiCleanSchema(v))
			}
			return out
		}
		return schema
	}
	out := map[string]any{}
	for k, v := range m {
		if !geminicliAllowed(k) {
			continue
		}
		switch k {
		case "properties":
			props, ok := v.(map[string]any)
			if !ok {
				continue
			}
			clean := make(map[string]any, len(props))
			for pk, pv := range props {
				clean[pk] = GeminiCleanSchema(pv)
			}
			out["properties"] = clean
		case "items":
			out["items"] = GeminiCleanSchema(v)
		case "enum":
			list, ok := v.([]any)
			if !ok {
				continue
			}
			strs := make([]any, 0, len(list))
			for _, e := range list {
				if s, ok := e.(string); ok {
					strs = append(strs, s)
				}
			}
			if len(strs) > 0 {
				out["enum"] = strs
			}
		case "type":
			var types []string
			switch t := v.(type) {
			case string:
				types = []string{t}
			case []any:
				for _, e := range t {
					if s, ok := e.(string); ok {
						types = append(types, s)
					}
				}
			}
			nullable := false
			for _, t := range types {
				if t == "null" {
					nullable = true
				}
			}
			if nullable {
				out["nullable"] = true
			}
			for _, t := range types {
				if t != "" && t != "null" {
					out["type"] = strings.ToUpper(t)
					break
				}
			}
		default:
			out[k] = v
		}
	}
	return out
}
