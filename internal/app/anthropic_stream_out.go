// Anthropic Messages 流式输出转换：chat SSE → Anthropic 事件流
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"bytes"
	"encoding/json"
	"strings"
)

// frameSepBytes SSE 帧分隔符（responses 转换器共用，避免各自分配）。
var frameSepBytes = []byte("\n\n")

// anthropicOutState chat→Anthropic 转换器的流状态
type anthropicOutState struct {
	buf       []byte      // 未消费完的原始字节缓冲（[]byte+append，避免 += 反复整串复制）
	started   bool        // message_start 是否已发
	ended     bool        // message_stop 是否已发
	openIndex int         // 当前打开的内容块序号；-1 表示无打开块
	openType  string      // 当前打开块类型：thinking / text / tool_use
	nextIndex int         // 下一个可用块序号
	toolMap   map[int]int // chat 侧 tool_call index → Anthropic 侧 content block index
	finish    string      // 上游 finish_reason
	inTokens  int
	outTokens int
	cacheRead int
	estimate  func(*Usage) *Usage
	model     string
	msgID     string
}

// AnthropicStreamConverter chat SSE → Anthropic Messages SSE 的流式转换器
type AnthropicStreamConverter struct {
	st anthropicOutState
}

// NewAnthropicStreamConverter 创建转换器
//
// modelHint 上游模型名：chunk 未带 model 字段时用作兜底（客户端会显示这个值）。
func NewAnthropicStreamConverter(modelHint string) *AnthropicStreamConverter {
	return &AnthropicStreamConverter{
		st: anthropicOutState{
			openIndex: -1,
			toolMap:   map[int]int{},
			model:     modelHint,
			msgID:     "msg_" + randomHex(16),
		},
	}
}

// Feed 喂入一段上游原始字节，返回要写给客户端的事件流文本
//
// 返回空串表示这一段还没凑满一帧（继续等下一个 chunk）。
func (c *AnthropicStreamConverter) Feed(chunk string) string {
	// 用 []byte + append 累积，避免 st.buf += chunk 的整串复制；
	// 消费后把剩余字节 copy 回缓冲头部，不长期持有已消费前缀的底层数组。
	buf := append(c.st.buf, chunk...)
	start := 0
	var out strings.Builder
	for {
		rel := bytes.Index(buf[start:], frameSepBytes)
		if rel < 0 {
			break
		}
		pos := start + rel
		c.frame(string(buf[start:pos]), &out)
		start = pos + 2
	}
	if start > 0 {
		c.st.buf = append(buf[:0], buf[start:]...)
	} else {
		c.st.buf = buf
	}
	return out.String()
}

// Finish 流结束时调用：冲刷残留缓冲，补发收尾事件
//
// 上游直接断流（没有 [DONE]）时也必须给出完整的收尾序列，否则客户端会一直等。
func (c *AnthropicStreamConverter) Finish() string {
	var out strings.Builder
	// 残留缓冲里可能还有一帧没被 "\n\n" 终结，尽力解析
	if rest := strings.TrimSpace(string(c.st.buf)); rest != "" {
		c.frame(rest, &out)
		c.st.buf = nil
	}
	c.finishMessage(&out)
	return out.String()
}

// Usage 已采集的 token 用量（写日志与扣费要用）
func (c *AnthropicStreamConverter) Usage() *Usage {
	if c.st.inTokens == 0 && c.st.outTokens == 0 {
		return nil
	}
	u := Usage{Prompt: c.st.inTokens, Completion: c.st.outTokens, Cached: c.st.cacheRead}
	u.Total = u.Prompt + u.Completion
	return &u
}

// DisplayUsage 下发给客户端的展示用量（含本地缓存估算）
func (c *AnthropicStreamConverter) DisplayUsage() *Usage {
	if c.st.inTokens == 0 && c.st.outTokens == 0 {
		return nil
	}
	u := c.Usage()
	if c.st.estimate != nil {
		if d := c.st.estimate(u); d != nil {
			u = d
		}
	}
	return u
}

// SetEstimate 设置收尾 usage 的本地缓存估算钩子（在输出 message_delta 前调用）
func (c *AnthropicStreamConverter) SetEstimate(fn func(*Usage) *Usage) { c.st.estimate = fn }

// FinishReason 上游结束原因（写 request_logs.finish_reason）
func (c *AnthropicStreamConverter) FinishReason() string { return c.st.finish }

// ---------------------------------------------------------------- 内部

// emit 输出一条 event+data 双行 SSE 帧
//
// Anthropic 客户端按 event 行分派，event 名必须与 data.type 一致。
func (c *AnthropicStreamConverter) emit(out *strings.Builder, event string, data map[string]any) {
	out.WriteString("event: " + event + "\n")
	out.WriteString("data: " + mustJSONLine(data) + "\n\n")
}

// frame 解析一帧 chat SSE 原始文本（"\n\n" 之间的内容）
func (c *AnthropicStreamConverter) frame(raw string, out *strings.Builder) {
	data := ""
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "data:") {
			data = strings.TrimSpace(line[5:])
			break
		}
	}
	if data == "" {
		return
	}
	if data == "[DONE]" {
		c.finishMessage(out)
		return
	}
	var j map[string]any
	if json.Unmarshal([]byte(data), &j) != nil {
		return
	}
	if c.st.model == "" {
		if m, ok := j["model"].(string); ok {
			c.st.model = m
		}
	}
	if u, ok := j["usage"].(map[string]any); ok {
		if _, has := u["prompt_tokens"]; has {
			c.st.inTokens = firstInt(u, "prompt_tokens")
		}
		if _, has := u["completion_tokens"]; has {
			c.st.outTokens = firstInt(u, "completion_tokens")
		}
		if cr := ExtractUsageTokens(u).Cached; cr > 0 {
			c.st.cacheRead = cr
		}
	}
	ch := firstChoice(j)
	if ch == nil {
		return
	}
	if fr, ok := ch["finish_reason"].(string); ok && fr != "" {
		c.st.finish = fr
	}
	if d, ok := ch["delta"].(map[string]any); ok {
		c.handleDelta(d, out)
	}
}

// firstChoice 取 choices[0]
func firstChoice(j map[string]any) map[string]any {
	choices, ok := j["choices"].([]any)
	if !ok || len(choices) == 0 {
		return nil
	}
	ch, _ := choices[0].(map[string]any)
	return ch
}

// ---- 合并自 anthropic_stream_out_part2.go ----

// 本文件由 anthropic_stream_out.go 按职责拆分而来（原文件超 200 行硬上限）。

// messageStart 懒发 message_start + ping
func (c *AnthropicStreamConverter) messageStart(out *strings.Builder) {
	if c.st.started {
		return
	}
	c.st.started = true
	c.emit(out, "message_start", map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id":            c.st.msgID,
			"type":          "message",
			"role":          "assistant",
			"model":         c.st.model,
			"content":       []any{},
			"stop_reason":   nil,
			"stop_sequence": nil,
			"usage": map[string]any{
				"input_tokens":  c.st.inTokens,
				"output_tokens": 0,
			},
		},
	})
	c.emit(out, "ping", map[string]any{"type": "ping"})
}

// blockOpen 打开一个内容块（先闭合上一个）
func (c *AnthropicStreamConverter) blockOpen(out *strings.Builder, typ string, extra map[string]any) {
	c.blockClose(out)
	idx := c.st.nextIndex
	c.st.nextIndex++
	c.st.openIndex = idx
	c.st.openType = typ

	block := map[string]any{"type": typ}
	for k, v := range extra {
		block[k] = v
	}
	if typ == "tool_use" {
		// tool_use 的 input 必须是空对象而非空数组
		block["input"] = map[string]any{}
	} else if typ == "thinking" {
		block["thinking"] = ""
	} else {
		block["text"] = ""
	}
	c.emit(out, "content_block_start", map[string]any{
		"type":          "content_block_start",
		"index":         idx,
		"content_block": block,
	})
}

// blockClose 闭合当前内容块（无打开块时是空操作）
func (c *AnthropicStreamConverter) blockClose(out *strings.Builder) {
	if c.st.openIndex < 0 {
		return
	}
	c.emit(out, "content_block_stop", map[string]any{
		"type":  "content_block_stop",
		"index": c.st.openIndex,
	})
	c.st.openIndex = -1
	c.st.openType = ""
}

// handleDelta 处理一个 chat delta：thinking / text / tool_calls
//
// 顺序与 PHP 一致：先 reasoning_content，再 content，最后 tool_calls。
// 不能调换——上游可能在同一帧里同时给 thinking 与 text。
func (c *AnthropicStreamConverter) handleDelta(d map[string]any, out *strings.Builder) {
	if reasoning := strOf(d, "reasoning_content"); reasoning != "" {
		if c.st.openType != "thinking" {
			c.messageStart(out)
			c.blockOpen(out, "thinking", nil)
		}
		c.emit(out, "content_block_delta", map[string]any{
			"type":  "content_block_delta",
			"index": c.st.openIndex,
			"delta": map[string]any{"type": "thinking_delta", "thinking": reasoning},
		})
	}

	if text, ok := d["content"].(string); ok && text != "" {
		if c.st.openType != "text" {
			c.messageStart(out)
			c.blockOpen(out, "text", nil)
		}
		c.emit(out, "content_block_delta", map[string]any{
			"type":  "content_block_delta",
			"index": c.st.openIndex,
			"delta": map[string]any{"type": "text_delta", "text": text},
		})
	}

	if tcs, ok := d["tool_calls"].([]any); ok {
		c.handleTools(tcs, out)
	}
}

// handleTools 工具调用增量：首现时开 tool_use 块，其后逐段吐 partial_json
func (c *AnthropicStreamConverter) handleTools(tcs []any, out *strings.Builder) {
	for _, item := range tcs {
		tc, ok := item.(map[string]any)
		if !ok {
			continue
		}
		ci := firstInt(tc, "index")
		fn, _ := tc["function"].(map[string]any)

		if _, seen := c.st.toolMap[ci]; !seen {
			c.messageStart(out)
			name := ""
			if fn != nil {
				name = strOf(fn, "name")
			}
			id := strOf(tc, "id")
			if id == "" {
				id = "toolu_" + randomHex(16)
			}
			blockIdx := c.st.nextIndex
			c.blockOpen(out, "tool_use", map[string]any{"id": id, "name": name})
			c.st.toolMap[ci] = blockIdx
		}

		if fn == nil {
			continue
		}
		partial := strOf(fn, "arguments")
		if partial == "" {
			continue
		}
		c.emit(out, "content_block_delta", map[string]any{
			"type":  "content_block_delta",
			"index": c.st.toolMap[ci],
			"delta": map[string]any{"type": "input_json_delta", "partial_json": partial},
		})
	}
}

// finishMessage 收尾：闭合块 + message_delta(stop_reason) + message_stop
//
// 空响应（从没收到任何 delta）也要走完整序列：先补 message_start，
// 再给一个空 text 块，否则客户端拿到的是零事件流。
func (c *AnthropicStreamConverter) finishMessage(out *strings.Builder) {
	if c.st.ended {
		return
	}
	c.st.ended = true
	c.messageStart(out)
	c.blockClose(out)
	usage := map[string]any{
		"input_tokens":  c.st.inTokens,
		"output_tokens": c.st.outTokens,
	}
	if d := c.DisplayUsage(); d != nil && d.Cached > 0 {
		usage["cache_read_input_tokens"] = d.Cached
	}
	c.emit(out, "message_delta", map[string]any{
		"type": "message_delta",
		"delta": map[string]any{
			"stop_reason":   AnthropicStopReason(c.st.finish),
			"stop_sequence": nil,
		},
		"usage": usage,
	})
	c.emit(out, "message_stop", map[string]any{"type": "message_stop"})
}

// ---- 合并自 anthropic_stream_out_part3.go ----

// 本文件由 anthropic_stream_out.go 按职责拆分而来（原文件超 200 行硬上限）。

// AnthropicStopReason chat finish_reason → Anthropic stop_reason
//
// 对应 PHP anthropic_stop_reason()：未知值一律 end_turn（不能让客户端看到 null）。
func AnthropicStopReason(finish string) string {
	switch finish {
	case "tool_calls", "function_call":
		return "tool_use"
	case "length":
		return "max_tokens"
	default:
		return "end_turn"
	}
}
