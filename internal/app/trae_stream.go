// Trae SSE 事件流 → OpenAI chat 形状（protocol=trae 专用）。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"encoding/json"
	"regexp"
	"strings"
)

// TraeStreamConverter Trae SSE → OpenAI chat SSE 转换器
type TraeStreamConverter struct {
	buf        string
	id         string
	created    int64
	model      string
	usage      *Usage
	sawTool    bool
	sawContent bool
	sawReply   bool
	lastErr    string
	finished   bool
	finalized  bool
	sseErr     string
	estimate   func(*Usage) *Usage
	display    *Usage

	// toolIDs 按 tool_call index 记忆已下发的 id。
	// 详细决策记录已移入知识库与提交说明。
	toolIDs map[int]string

	lastEvent        string // 当前事件名（event: 行与 data: 行成对）
	lastFinishReason string
}

// NewTraeStreamConverter 构造转换器
func NewTraeStreamConverter(modelHint string) *TraeStreamConverter {
	return &TraeStreamConverter{
		id:      "chatcmpl-trae-" + randomHex(16),
		created: nowMs() / 1000,
		model:   modelHint,
		toolIDs: map[int]string{},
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
		// 缓存字段必须一起取（2026-12-11）：上游 token_usage 事件**本来就带**
		// 详细决策记录已移入知识库与提交说明。
		c.usage = usageOfMap(data)
		return ""
	case "error":
		msg := strOf(data, "message")
		if msg == "" {
			msg = payload
		}
		if code := intOf(data, "code"); code == 3004 || code == 4011 || code == 4017 {
			msg = "Trae 上游限流（code " + Itoa(code) + "）：" + msg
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

// ---- 合并自 trae_stream_part2.go ----

// 本文件由 trae_stream.go 按职责拆分而来（原文件超 200 行硬上限）。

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
			c.sawReply = true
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
			// 详细决策记录已移入知识库与提交说明。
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
	// 上游报错但已输出正文/工具调用：把错误作为可见正文补一段。
	// 仅有思考链时不算交付了回答，补提示会污染已输出内容且误导客户端当作正常完成；
	// 这类错误仍通过 SSEError 上报（见 streamfail）。
	if c.lastErr != "" && (c.sawReply || c.sawTool) {
		delta := map[string]any{"content": "\n\n[上游提示] " + c.lastErr}
		out.WriteString("data: " + mustJSONLine(c.chatChunk(delta, nil)) + "\n\n")
	}
	// 正常结束帧
	out.WriteString("data: " + mustJSONLine(c.chatChunk(map[string]any{}, fr)) + "\n\n")
	// usage 帧（OpenAI 兼容客户端从 chunk 里读 usage）
	if c.usage != nil {
		usage := c.usage
		if c.estimate != nil {
			if e := c.estimate(usage); e != nil {
				usage = e
			}
		}
		c.display = usage
		u := map[string]any{
			"prompt_tokens":     usage.Prompt,
			"completion_tokens": usage.Completion,
			"total_tokens":      usage.Total,
		}
		// 缓存命中必须一并下发给客户端（2026-12-25）：此前只写三个基础字段，
		// 客户端永远看不到 cached_tokens，命中率恒显示 0%。
		if usage.Cached > 0 {
			u["prompt_tokens_details"] = map[string]any{"cached_tokens": usage.Cached}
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

// Usage 已采集的用量（上游原始值，用于计费）
func (c *TraeStreamConverter) Usage() *Usage { return c.usage }

// DisplayUsage 下发客户端的展示用量（含本地缓存估算）
func (c *TraeStreamConverter) DisplayUsage() *Usage { return c.display }

// SetEstimate 设置收尾 usage 的本地缓存估算钩子（在输出 usage 帧前调用）
func (c *TraeStreamConverter) SetEstimate(fn func(*Usage) *Usage) { c.estimate = fn }

// mustJSONLine JSON 序列化（不转义 HTML，保持中文原样）
func mustJSONLine(v any) string {
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimRight(sb.String(), "\n")
}

// usageOfMap 把上游 token_usage 事件转成 Usage（含缓存命中）
// 详细决策记录已移入知识库与提交说明。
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
