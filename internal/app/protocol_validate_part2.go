// 本文件由 protocol_validate.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"strings"
)

func stringSliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// protocolEachMessageRules 逐条消息结构规则：assistant 结构、tool_calls.id、arguments、多模态块
func protocolEachMessageRules(msgs []any) []string {
	found := map[string]bool{}
	var order []string
	add := func(rule string) {
		if !found[rule] {
			found[rule] = true
			order = append(order, rule)
		}
	}

	seenIDs := map[string]bool{}
	for _, item := range msgs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role := strOf(m, "role")
		tc, hasTC := m["tool_calls"].([]any)
		content := m["content"]

		// assistant 结构：带 tool_calls 时 content 可为 null；不带时应有内容
		if role == "assistant" && (!hasTC || len(tc) == 0) && (content == nil || content == "") {
			add(RuleAssistantEmpty)
		}
		if hasTC {
			for _, r := range protocolToolCallsRules(tc, seenIDs) {
				add(r)
			}
		}
		// 多模态内容块：只识别已知块类型，未知块记录
		if parts, ok := content.([]any); ok {
			for _, part := range parts {
				pm, ok := part.(map[string]any)
				if !ok {
					continue
				}
				if !protocolKnownBlockTypes[strOf(pm, "type")] {
					add(RuleMediaBlockUnknown)
				}
			}
		}
	}
	return order
}

// protocolToolCallsRules 单个 assistant 的 tool_calls 规则
//
// id 非空且唯一、arguments 是合法 JSON 且非空。
// seenIDs 跨消息累计（检测全局重复）。
func protocolToolCallsRules(tc []any, seenIDs map[string]bool) []string {
	found := map[string]bool{}
	var order []string
	add := func(rule string) {
		if !found[rule] {
			found[rule] = true
			order = append(order, rule)
		}
	}

	for _, item := range tc {
		call, ok := item.(map[string]any)
		if !ok {
			add(RuleToolCallIDMissing)
			continue
		}
		id := strings.TrimSpace(strOf(call, "id"))
		if id == "" {
			add(RuleToolCallIDMissing)
		} else if seenIDs[id] {
			add(RuleToolCallIDDup)
		} else {
			seenIDs[id] = true
		}

		var args any
		if fn, ok := call["function"].(map[string]any); ok {
			args = fn["arguments"]
		}
		switch v := args.(type) {
		case nil:
			add(RuleToolArgsEmpty)
		case string:
			if v == "" {
				add(RuleToolArgsEmpty)
			} else {
				// arguments 必须是合法 JSON（上游普遍按字符串解析后再校验 schema）
				var decoded any
				if json.Unmarshal([]byte(v), &decoded) != nil {
					add(RuleToolArgsInvalid)
				}
			}
		}
	}
	return order
}

// protocolToolPairingOrphan 检测 tool_call_id 配对断裂
//
// 每条 role=tool 的 tool_call_id 必须出现在此前某条 assistant 的 tool_calls 中。
// 这是唯一可能升级为「拦截」的规则。
func protocolToolPairingOrphan(msgs []any) bool {
	declared := map[string]bool{}
	for _, item := range msgs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		role := strOf(m, "role")
		if role == "assistant" {
			if tcs, ok := m["tool_calls"].([]any); ok {
				for _, c := range tcs {
					if call, ok := c.(map[string]any); ok {
						if id := strings.TrimSpace(strOf(call, "id")); id != "" {
							declared[id] = true
						}
					}
				}
			}
			continue
		}
		if role != "tool" {
			continue
		}
		tid := strings.TrimSpace(strOf(m, "tool_call_id"))
		if tid == "" || !declared[tid] {
			return true
		}
	}
	return false
}
