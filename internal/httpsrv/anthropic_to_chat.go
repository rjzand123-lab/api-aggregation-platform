// Anthropic messages 请求 → chat 形状的转换（从 chat_part4.go 拆出）
//
// 拆分理由（2026-12-05）：补齐 tools / tool_use / tool_result 的转换后
// chat_part4.go 涨到 264 行，超过 240 行死线。本函数是「入向协议转换」，
// 与 chat_part4.go 里的小工具函数（intOfMap / countMessages 等）职责不同，
// 按职责拆开而不是压缩代码。
package httpsrv

import (
	"aiapigo/internal/app"
)

// AnthropicToChat Anthropic messages 请求 → chat 形状
//
// ## 2026-12-05 补全（此前是「Anthropic 接口用不了」的根因）
//
// 旧实现只搬 model/stream/max_tokens/temperature/top_p + 纯文本消息：
//
//   - **tools / tool_choice 完全没搬** → 上游收不到工具定义，模型回答
//     「我没有 bash 工具」，agent 循环第一轮就结束
//   - content 块里的 **tool_use / tool_result 被丢成空文本** → 多轮对话里
//     历史工具调用彻底消失，模型看不懂上一轮做了什么
//
// 转换细节见 app/anthropic_request_in.go（字段名 input_schema ↔ parameters
// 不同、input 要字符串化、tool_result 要变成 role=tool 消息）。
func AnthropicToChat(body map[string]any) map[string]any {
	// 同名字段直接搬（stop_sequences → stop 是唯一的改名，单独处理）
	out := map[string]any{}
	for _, k := range []string{"model", "stream", "max_tokens", "temperature", "top_p"} {
		if v, ok := body[k]; ok {
			out[k] = v
		}
	}
	if v, ok := body["stop_sequences"]; ok {
		out["stop"] = v
	}
	// 工具定义：input_schema → parameters
	if tools, ok := body["tools"].([]any); ok && len(tools) > 0 {
		if conv := app.AnthropicToolsToChat(tools); len(conv) > 0 {
			out["tools"] = conv
			if tc := app.AnthropicToolChoiceToChat(body["tool_choice"]); tc != nil {
				out["tool_choice"] = tc
			}
		}
	}
	// 思考控制：Anthropic 的 thinking.budget_tokens 在 chat 侧是 reasoning_effort
	// 的语义来源之一，这里只做开关透传（强度归一由 AdaptFields 负责）。
	if th, ok := body["thinking"].(map[string]any); ok {
		out["thinking"] = th
	}

	out["messages"] = anthropicMessagesToChat(body)
	return out
}

// anthropicMessagesToChat Anthropic messages 数组 → chat messages
//
// 三种块各自变成不同的消息形态：
//
//	text         → 消息正文
//	tool_use     → 同一条 assistant 消息的 tool_calls
//	tool_result  → 独立的 role=tool 消息
//
// ## 空消息必须丢弃（实测 400 的来源）
//
// Anthropic 把工具结果放在 **user 消息的 content 块**里，chat 侧它是
// 独立的 role=tool 消息。若为承载 tool_result 的那条 user 消息也生成
// 一条 role=user、content="" 的空消息，上游会直接拒绝：
//
//	讯飞 spark：HTTP 400 请求参数不被接受
//
// 判据：有正文或有 tool_calls 才保留消息；只有 tool_result 的那条不保留。
func anthropicMessagesToChat(body map[string]any) []any {
	msgs := make([]any, 0, 8)
	if sys := app.AnthropicSystemText(body["system"]); sys != "" {
		msgs = append(msgs, map[string]any{"role": "system", "content": sys})
	}
	arr, ok := body["messages"].([]any)
	if !ok {
		return msgs
	}
	for _, m := range arr {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		role, _ := mm["role"].(string)
		text, calls, results := app.AnthropicContentToChat(mm["content"])
		msg := map[string]any{"role": role, "content": text}
		if len(calls) > 0 {
			msg["tool_calls"] = calls
		}
		if text != "" || len(calls) > 0 {
			msgs = append(msgs, msg)
		}
		for _, r := range results {
			rm, _ := r.(map[string]any)
			id, _ := rm["tool_use_id"].(string)
			body, _ := rm["content"].(string)
			msgs = append(msgs, map[string]any{
				"role":         "tool",
				"tool_call_id": id,
				"content":      body,
			})
		}
	}
	return msgs
}