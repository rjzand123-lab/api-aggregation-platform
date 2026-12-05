// Anthropic 入向请求 → chat 形状（补全 tools 与工具块）
//
// ## 为什么单独成文件（2026-12-05）
//
// `httpsrv.AnthropicToChat` 原来只搬 model/stream/max_tokens/temperature/top_p
// 和纯文本消息，**完全没处理 tools、tool_choice，也把 content 块里的
// tool_use / tool_result 丢成空文本**。后果：
//
//   - 客户端带工具调 /v1/messages，上游根本收不到 tools（模型回答
//     「我没有 bash 工具」），agent 循环第一轮就结束；
//   - 多轮对话里 assistant 的 tool_use 与 user 的 tool_result 全部退化成
//     空字符串，历史工具调用彻底消失，模型看不懂上一轮做了什么。
//
// 这就是「OpenAI 接口正常、Anthropic 接口用不了」的根因。两份实现
// （chat→anthropic 出向、anthropic→chat 入向）必须对称，缺一半等于没做。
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

// anthropicContentToChat 把一个 Anthropic content（字符串或块数组）转成
// chat 的 (文本, tool_calls, tool_results)
//
// 三种块都要认：
//
//	text         → 文本
//	tool_use     → assistant.tool_calls（历史里模型的调用）
//	tool_result  → role=tool 的消息（历史里工具的输出）
//
// thinking 块丢弃：它是模型的思考产物，回灌给上游没有意义
// （与 responses 路径对 reasoning 项的处理一致）。
func AnthropicContentToChat(content any) (string, []any, []any) {
	if s, ok := content.(string); ok {
		return s, nil, nil
	}
	blocks, ok := content.([]any)
	if !ok {
		return AnthropicTextOf(content), nil, nil
	}
	text := ""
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
//
// 反向映射（与 anthropic_part2.go 的 chatToolChoiceToAnthropic 对称）：
//
//	{type:"auto"}     → "auto"
//	{type:"any"}      → "required"
//	{type:"none"}     → "none"
//	{type:"tool",name} → {type:"function",function:{name}}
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
