// Kiro 请求体消息/工具映射（protocol=kiro 专用，对应 PHP common/kiro-messages.php）。
//
// OpenAI messages → Kiro conversationState 的 history + currentMessage：
// Kiro 要求 user/assistant 交替，连续同角色合并；system 提示合并进首条 user。
// tools 为空时注入 no_tool_available 占位工具（上游对空数组直接报错）。
package app

import (
	"crypto/sha1"
	"encoding/hex"
	"strings"
)

const kiroEmptyPlaceholder = "(empty placeholder)"

// KiroText OpenAI message content（字符串或 parts[]）→ 纯文本
func KiroText(content any) string {
	if s, ok := content.(string); ok {
		return s
	}
	arr, ok := content.([]any)
	if !ok {
		return ""
	}
	out := make([]string, 0, len(arr))
	for _, p := range arr {
		pm, ok := p.(map[string]any)
		if !ok {
			continue
		}
		if strOf(pm, "type") == "text" {
			if t := strOf(pm, "text"); t != "" {
				out = append(out, t)
			}
		}
	}
	return strings.Join(out, "\n")
}

// KiroTools OpenAI tools → Kiro toolSpecification[]
//
// 为空时注入 no_tool_available 占位工具（上游不接受空数组）。
func KiroTools(body map[string]any) []any {
	out := []any{}
	tools, _ := body["tools"].([]any)
	for _, t := range tools {
		tm, ok := t.(map[string]any)
		if !ok {
			continue
		}
		fn, ok := tm["function"].(map[string]any)
		if !ok {
			continue
		}
		name := strings.TrimSpace(strOf(fn, "name"))
		if name == "" {
			continue
		}
		// 超长名截断（上游限制 64 字符）
		if len([]rune(name)) > 64 {
			sum := sha1.Sum([]byte(name))
			name = string([]rune(name)[:55]) + "_" + hex.EncodeToString(sum[:])[:8]
		}
		desc := strings.TrimSpace(strOf(fn, "description"))
		if desc == "" {
			desc = "Tool: " + name
		}
		schema, ok := fn["parameters"].(map[string]any)
		if !ok {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, map[string]any{
			"toolSpecification": map[string]any{
				"name":        name,
				"description": desc,
				"inputSchema": map[string]any{"json": schema},
			},
		})
	}
	if len(out) > 0 {
		return out
	}
	return []any{map[string]any{
		"toolSpecification": map[string]any{
			"name":        "no_tool_available",
			"description": "No tools are available for this request.",
			"inputSchema": map[string]any{"json": map[string]any{"type": "object", "properties": map[string]any{}}},
		},
	}}
}

// KiroSplitMessages OpenAI messages → {history, current}
//
// 精确对齐 PHP kiro_split_messages：
//   - system/developer 收集后合并进首条 user（若首条不是 user 则前置一条 user）
//   - 空文本用 "(empty placeholder)" 占位（上游对空内容报错）
//   - 非 user/assistant 角色一律当 user
//   - 连续同角色合并
//   - 最后一条若为 user 则作为 current（从 history 弹出）
//   - assistant 条目只带 content（不带 modelId）
func KiroSplitMessages(messages []any, model string) map[string]any {
	turns := []map[string]any{}
	system := []string{}

	for _, m := range messages {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		role := strOf(mm, "role")
		if role == "" {
			role = "user"
		}
		text := KiroText(mm["content"])

		if role == "system" || role == "developer" {
			if text != "" {
				system = append(system, text)
			}
			continue
		}
		if role != "user" && role != "assistant" {
			role = "user"
		}
		if text == "" {
			text = kiroEmptyPlaceholder
		}

		last := len(turns) - 1
		if last >= 0 && turns[last]["role"] == role {
			turns[last]["content"] = turns[last]["content"].(string) + "\n\n" + text
		} else {
			turns = append(turns, map[string]any{"role": role, "content": text})
		}
	}

	// system 合并进首条 user
	sys := strings.Join(system, "\n\n")
	if sys != "" {
		if len(turns) > 0 && turns[0]["role"] == "user" {
			turns[0]["content"] = sys + "\n\n" + turns[0]["content"].(string)
		} else {
			turns = append([]map[string]any{{"role": "user", "content": sys}}, turns...)
		}
	}

	current := kiroEmptyPlaceholder
	if len(turns) > 0 && turns[len(turns)-1]["role"] == "user" {
		current = turns[len(turns)-1]["content"].(string)
		turns = turns[:len(turns)-1]
	}

	history := []any{}
	for _, t := range turns {
		if t["role"] == "assistant" {
			history = append(history, map[string]any{
				"assistantResponseMessage": map[string]any{
					"content": t["content"],
				},
			})
			continue
		}
		history = append(history, map[string]any{
			"userInputMessage": map[string]any{
				"content": t["content"],
				"modelId": model,
				"origin":  "AI_EDITOR",
			},
		})
	}

	return map[string]any{"history": history, "current": current}
}
