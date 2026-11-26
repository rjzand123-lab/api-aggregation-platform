// 测试响应正文提取（OpenAI 与 Anthropic 两种形状）。
//
// 从 source_test_pipeline.go 拆出（原文件 236 行，超 200 行硬上限）。
//
// 为什么必须认两种形状：旧实现只读 choices[0].message.content，
// Anthropic Messages 源回的是 content:[{type:"text",text:...}]，
// 于是每次都被判成「上游没有返回任何结果」——测试结论与线上相反。
//
// 关联：source_test_pipeline.go（调用方）、response.go 的 ExtractUsageTokens
// （同一套双形状口径，改这里时那边要一起看）。
package app

import "strings"

// extractTestBody 从归一后的响应里取正文与「是否有工具调用」
//
// 支持两种形状（ExtractUsageTokens 也是同样的双形状口径）：
//
//	OpenAI    choices[0].message.content / message.tool_calls
//	Anthropic content[{type:"text"}]        / stop_reason == "tool_use"
func extractTestBody(parsed map[string]any) (string, bool) {
	// Anthropic Messages 形状优先判断：它一定有 content 数组
	if arr, ok := parsed["content"].([]any); ok {
		var sb strings.Builder
		hasTool := false
		for _, item := range arr {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			switch strOf(m, "type") {
			case "text":
				sb.WriteString(strOf(m, "text"))
			case "tool_use":
				hasTool = true
			}
		}
		if strings.EqualFold(strOf(parsed, "stop_reason"), "tool_use") {
			hasTool = true
		}
		return strings.TrimSpace(sb.String()), hasTool
	}

	choices, _ := parsed["choices"].([]any)
	if len(choices) == 0 {
		return "", false
	}
	choice, _ := choices[0].(map[string]any)
	msg, _ := choice["message"].(map[string]any)
	text := strings.TrimSpace(strOf(msg, "content"))
	hasTool := false
	if tcs, ok := msg["tool_calls"].([]any); ok && len(tcs) > 0 {
		hasTool = true
	}
	return text, hasTool
}
