// 本文件由 trae_stream.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"strings"
)

// handleOutput 处理一个 output 事件
func (c *TraeStreamConverter) handleOutput(data map[string]any) string {
	var out strings.Builder
	delta := map[string]any{}

	// reasoning_content：思考链（OpenAI 用 reasoning_content 字段）
	if rc, ok := data["reasoning_content"].(string); ok && rc != "" {
		delta["reasoning_content"] = rc
		c.sawContent = true
	}
	// response：正文（需清洗自造的 function call 标记）
	if resp, ok := data["response"].(string); ok {
		if cleaned := traeCleanContent(resp); cleaned != "" {
			delta["content"] = cleaned
			c.sawContent = true
		}
	}
	// tool_calls：字段名是 function_call，且分片下发
	if tcs, ok := data["tool_calls"].([]any); ok && len(tcs) > 0 {
		calls := make([]any, 0, len(tcs))
		for _, tc := range tcs {
			tcm, ok := tc.(map[string]any)
			if !ok {
				continue
			}
			fn, _ := tcm["function_call"].(map[string]any)
			if fn == nil {
				if v, ok := tcm["function"].(map[string]any); ok {
					fn = v
				}
			}
			call := map[string]any{
				"index": intOf(tcm, "index"),
				"type":  "function",
			}
			// id / name 只在首片，后续片没有——不能按「无名」丢弃。
			//
			// id 为空时必须补一个并按 index 记忆：下游客户端会把 tool_calls.id
			// 当作 tool 结果的配对键，空 id 会让结果永远配不上，会话落盘时
			// 直接报 toolCallId 与 tool source 不匹配。同一 index 后续分片沿用
			// 同一 id，否则多片各生成一个同样会断配对。
			idx := intOf(tcm, "index")
			id := strOf(tcm, "id")
			if id != "" {
				c.toolIDs[idx] = id
			} else if saved, ok := c.toolIDs[idx]; ok {
				id = saved
			} else {
				id = "call_trae_" + randomHex(16)
				c.toolIDs[idx] = id
			}
			call["id"] = id
			if fn != nil {
				fc := map[string]any{}
				if n := strOf(fn, "name"); n != "" {
					fc["name"] = n
				}
				if a := strOf(fn, "arguments"); a != "" {
					fc["arguments"] = a
				}
				if len(fc) > 0 {
					call["function"] = fc
				}
			}
			calls = append(calls, call)
		}
		if len(calls) > 0 {
			delta["tool_calls"] = calls
			c.sawTool = true
		}
	}

	if len(delta) == 0 {
		return ""
	}
	chunk := c.chatChunk(delta, nil)
	out.WriteString("data: " + mustJSONLine(chunk) + "\n\n")
	return out.String()
}

// Finish 收尾：补 finish_reason 帧、usage 帧与 [DONE]
//
// 上游可能只发 error 就断流，此时补一段可见提示，避免客户端把「说一半」当完整回答。
func (c *TraeStreamConverter) Finish() string {
	if c.finalized {
		return ""
	}
	c.finalized = true
	var out strings.Builder

	// 有工具调用时上游仍报 stop，必须改写为 tool_calls
	fr := c.lastFinishReason
	if fr == "" {
		fr = "stop"
	}
	if c.sawTool && fr == "stop" {
		fr = "tool_calls"
	}
	// 上游报错但已输出内容：把错误作为可见正文补一段
	if c.lastErr != "" && c.sawContent {
		delta := map[string]any{"content": "\n\n[上游提示] " + c.lastErr}
		out.WriteString("data: " + mustJSONLine(c.chatChunk(delta, nil)) + "\n\n")
	}
	// 正常结束帧
	out.WriteString("data: " + mustJSONLine(c.chatChunk(map[string]any{}, fr)) + "\n\n")
	// usage 帧（OpenAI 兼容客户端从 chunk 里读 usage）
	if c.usage != nil {
		u := map[string]any{
			"prompt_tokens":     c.usage.Prompt,
			"completion_tokens": c.usage.Completion,
			"total_tokens":      c.usage.Total,
		}
		final := map[string]any{
			"id":      c.id,
			"object":  "chat.completion.chunk",
			"created": c.created,
			"model":   c.model,
			"choices": []any{},
			"usage":   u,
		}
		out.WriteString("data: " + mustJSONLine(final) + "\n\n")
	}
	out.WriteString("data: [DONE]\n\n")
	c.finished = true
	return out.String()
}

// SSEError 上游错误信息（流式错误时由调用方上报）
func (c *TraeStreamConverter) SSEError() string { return c.sseErr }

// Usage 已采集的用量
func (c *TraeStreamConverter) Usage() *Usage { return c.usage }

// mustJSONLine JSON 序列化（不转义 HTML，保持中文原样）
func mustJSONLine(v any) string {
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimRight(sb.String(), "\n")
}

// usageOfMap 把上游 token_usage 事件转成 Usage（含缓存命中）
//
// 单独一个函数而不是就地拼字面量：Trae 有两处解析 token_usage
// （流式 trae_stream.go、非流式 trae_aggregate_part2.go），此前各自拼一份
// 只含 prompt/completion/total 的 map，缓存字段在两处都被漏掉——这正是
// 「Trae 缓存恒为 0」的直接原因。收口到一处，改字段名不必再找两个地方。
//
// 复用 ExtractUsageTokens：它已覆盖 OpenAI（prompt_tokens_details.cached_tokens）、
// DeepSeek（prompt_cache_hit_tokens）、Anthropic（cache_read_input_tokens）
// 三种写法，与其它渠道同一口径。
func usageOfMap(data map[string]any) *Usage {
	if data == nil {
		return nil
	}
	u := ExtractUsageTokens(data)
	if u.Total == 0 {
		u.Total = u.Prompt + u.Completion
	}
	return &u
}
