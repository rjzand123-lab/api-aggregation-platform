// 本文件由 anthropic_stream_out.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strings"
)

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
	c.emit(out, "message_delta", map[string]any{
		"type": "message_delta",
		"delta": map[string]any{
			"stop_reason":   AnthropicStopReason(c.st.finish),
			"stop_sequence": nil,
		},
		"usage": map[string]any{
			"input_tokens":  c.st.inTokens,
			"output_tokens": c.st.outTokens,
		},
	})
	c.emit(out, "message_stop", map[string]any{"type": "message_stop"})
}
