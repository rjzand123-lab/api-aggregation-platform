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

	// toolIDs 按 tool_call index 记忆已下发的 id。
	//
	// 上游首片可能不带 id，缺了就永远没有：下游会话把 tool 结果回填时
	// 拿不到非空 id，配对校验直接失败（DSH 报
	// "tool/result at seq N requires toolCallId matching its tool source"）。
	// 因此首片缺 id 时生成一次并记忆，后续片沿用同一个值。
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
		// cache_read_input_tokens / cache_creation_input_tokens，只是此前没解析，
		// 于是 request_logs.cached_tokens 恒为 0，被误判成「Trae 不提供缓存明细」。
		//
		// 走 ExtractUsageTokens 而不是自己拼 map：它已覆盖 OpenAI / DeepSeek /
		// Anthropic 三种写法（prompt_tokens_details.cached_tokens、
		// prompt_cache_hit_tokens、cache_read_input_tokens），与其它渠道同一口径，
		// 避免此处再维护一份字段名清单。
		c.usage = usageOfMap(data)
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
