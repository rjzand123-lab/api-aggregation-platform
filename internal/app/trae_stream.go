// Trae SSE 事件流 → OpenAI chat 形状（protocol=trae 专用）。
//
// 上游事件（event: 行 + data: JSON）：
//
//	output       {response, reasoning_content, tool_calls:[{index,id,type,function_call:{name,arguments}}]}
//	token_usage  {prompt_tokens, completion_tokens, total_tokens}
//	error        {message}
//	done         {finish_reason}
//
// 与 OpenAI 的差异（必须转换，否则工具调用被丢、正文漏出 agent 标记）：
//   - tool_calls 内字段名是 function_call，且分片下发：id/name 只在首片，
//     后续片只有 index + arguments，不能按「无名」丢弃
//   - 有工具调用时上游仍报 finish_reason:"stop"，须改写成 "tool_calls"
//   - 没带 tools 时模型会自造 <|FunctionCallBegin|> 标记漏进正文，需清洗
//   - 上游可能只发 error 就断流，须保留 lastErrorHint 在兜底收尾时补可见提示
package app

import (
	"encoding/json"
	"regexp"
	"strings"
)

// TraeStreamConverter Trae SSE → OpenAI chat SSE 转换器
type TraeStreamConverter struct {
	buf      string
	id       string
	created  int64
	model    string
	usage    *Usage
	sawTool  bool
	sawContent bool
	lastErr  string
	finished bool
	finalized bool
	sseErr   string

	lastEvent        string // 当前事件名（event: 行与 data: 行成对）
	lastFinishReason string
}

// NewTraeStreamConverter 构造转换器
func NewTraeStreamConverter(modelHint string) *TraeStreamConverter {
	return &TraeStreamConverter{
		id:      "chatcmpl-trae-" + randomHex(16),
		created: nowMs() / 1000,
		model:   modelHint,
	}
}

var reTraeFunctionMarker = regexp.MustCompile(`<\|FunctionCall(Begin|End)\|>`)

// traeCleanContent 清洗模型自造的 function call 标记
func traeCleanContent(s string) string {
	if !strings.Contains(s, "<|FunctionCall") {
		return s
	}
	return reTraeFunctionMarker.ReplaceAllString(s, "")
}

// chatChunk 构造一条 OpenAI chat.completion.chunk
func (c *TraeStreamConverter) chatChunk(delta map[string]any, finish any) map[string]any {
	choice := map[string]any{
		"index": 0,
		"delta": delta,
	}
	if finish != nil {
		choice["finish_reason"] = finish
	} else {
		choice["finish_reason"] = nil
	}
	return map[string]any{
		"id":      c.id,
		"object":  "chat.completion.chunk",
		"created": c.created,
		"model":   c.model,
		"choices": []any{choice},
	}
}

// Feed 喂入一行 SSE 文本，返回要发给客户端的 SSE 文本（可能为空）
//
// 行形如 "event:output" / "data:{...}" / 空行。这里按行状态机处理：
// event 行记住事件名，data 行触发转换输出。
func (c *TraeStreamConverter) Feed(line string) string {
	if c.finished {
		return ""
	}
	trimmed := strings.TrimSpace(line)

	// 空行：事件边界，重置缓冲（但 event/data 是成对的，用 lastEvent 记录）
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "event:") {
		c.lastEvent = strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
		return ""
	}
	if !strings.HasPrefix(trimmed, "data:") {
		return ""
	}
	payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
	if payload == "" {
		return ""
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(payload), &data); err != nil {
		return ""
	}

	switch c.lastEvent {
	case "output":
		return c.handleOutput(data)
	case "token_usage":
		c.usage = &Usage{
			Prompt:     intOf(data, "prompt_tokens"),
			Completion: intOf(data, "completion_tokens"),
			Total:      intOf(data, "total_tokens"),
		}
		return ""
	case "error":
		msg := strOf(data, "message")
		if msg == "" {
			msg = payload
		}
		c.lastErr = msg
		c.sseErr = msg
		return ""
	case "done":
		if fr, ok := data["finish_reason"].(string); ok && fr != "" {
			c.lastFinishReason = fr
		}
		return ""
	}
	return ""
}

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
			// id / name 只在首片，后续片没有——不能按「无名」丢弃
			if id := strOf(tcm, "id"); id != "" {
				call["id"] = id
			}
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
