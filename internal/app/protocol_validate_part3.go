// 本文件由 protocol_validate.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"fmt"
	"strings"
)

// protocolToolOrphanDetail 指出第一条对不上的 tool 消息，供拦截文案定位
//
// 不给完整内容，避免回显用户数据。
func protocolToolOrphanDetail(msgs []any) string {
	declared := map[string]bool{}
	for i, item := range msgs {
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
		if tid == "" {
			return fmt.Sprintf("第 %d 条 tool 消息缺少 tool_call_id", i+1)
		}
		if !declared[tid] {
			return fmt.Sprintf("第 %d 条 tool 消息的 tool_call_id 在其之前没有对应的 tool_calls", i+1)
		}
	}
	return "工具调用配对不完整"
}
