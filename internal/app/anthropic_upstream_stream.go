// Anthropic 上游 SSE → OpenAI chat SSE 转换器（流式响应侧，修复 A4）。
package app

import (
	"bytes"
	"encoding/json"
	"strings"
)

// AnthropicChatStreamConverter Anthropic Messages SSE → chat SSE
type AnthropicChatStreamConverter struct {
	buf        []byte
	id         string
	model      string
	created    int64
	inTokens   int
	outTokens  int
	cacheRead  int
	toolBlocks map[int]int // Anthropic content_block index → chat tool_calls index
	nextTool   int
	stopReason string
	sawTool    bool
	finished   bool
	errMsg     string
}

// NewAnthropicChatStreamConverter 构造转换器；modelHint 用于 chunk.model 兜底
func NewAnthropicChatStreamConverter(modelHint string) *AnthropicChatStreamConverter {
	return &AnthropicChatStreamConverter{
		id:         "chatcmpl-anth-" + randomHex(16),
		model:      modelHint,
		created:    nowMs() / 1000,
		toolBlocks: map[int]int{},
	}
}

// Feed 喂入一行（或一段）SSE 文本，返回要写给客户端的 chat SSE
func (c *AnthropicChatStreamConverter) Feed(chunk string) string {
	if c.finished {
		return ""
	}
	if len(c.buf)+len(chunk) > streamMaxBufBytes {
		c.errMsg = "上游流缓冲超过 4MB 仍无完整帧，已终止该请求"
		c.buf = nil
		return ""
	}
	buf := append(c.buf, chunk...)
	start := 0
	var out strings.Builder
	for {
		rel := bytes.Index(buf[start:], frameSepBytes)
		if rel < 0 {
			break
		}
		pos := start + rel
		out.WriteString(c.frame(string(buf[start:pos])))
		start = pos + 2
	}
	if start > 0 {
		c.buf = append(buf[:0], buf[start:]...)
	} else {
		c.buf = buf
	}
	return out.String()
}

// Finish 流结束时冲刷残留并补收尾帧（上游无 message_stop 时也必须给客户端结束信号）
func (c *AnthropicChatStreamConverter) Finish() string {
	var out strings.Builder
	if rest := strings.TrimSpace(string(c.buf)); rest != "" {
		out.WriteString(c.frame(rest))
		c.buf = nil
	}
	if !c.finished && c.errMsg == "" {
		out.WriteString(c.closeChunk())
	}
	return out.String()
}

// SSEError 上游错误事件文案（空串表示无错）
func (c *AnthropicChatStreamConverter) SSEError() string { return c.errMsg }

// Usage 从 Anthropic message_start / message_delta 采集的用量
func (c *AnthropicChatStreamConverter) Usage() *Usage {
	if c.inTokens == 0 && c.outTokens == 0 {
		return nil
	}
	return &Usage{Prompt: c.inTokens, Completion: c.outTokens, Cached: c.cacheRead, Total: c.inTokens + c.outTokens}
}

// FinishReason 映射后的 chat finish_reason
func (c *AnthropicChatStreamConverter) FinishReason() string { return c.chatFinish() }

// frame 处理一帧 Anthropic SSE（"\n\n" 之间的文本）
func (c *AnthropicChatStreamConverter) frame(raw string) string {
	data := anthropicFrameData(raw)
	if data == "" {
		return ""
	}
	var j map[string]any
	if json.Unmarshal([]byte(data), &j) != nil || j == nil {
		return ""
	}
	typ := strOf(j, "type")
	switch typ {
	case "message_start":
		msg, _ := j["message"].(map[string]any)
		if id := strOf(msg, "id"); id != "" {
			c.id = id
		}
		if m := strOf(msg, "model"); m != "" {
			c.model = m
		}
		if u, ok := msg["usage"].(map[string]any); ok {
			c.inTokens = firstInt(u, "input_tokens")
			c.cacheRead = firstInt(u, "cache_read_input_tokens")
		}
		return c.chunk(map[string]any{"role": "assistant"}, nil)
	case "content_block_start":
		blk, _ := j["content_block"].(map[string]any)
		if strOf(blk, "type") == "tool_use" {
			c.sawTool = true
			bi := intOf(j, "index")
			ti := c.nextTool
			c.nextTool++
			c.toolBlocks[bi] = ti
			return c.chunk(map[string]any{"tool_calls": []any{map[string]any{
				"index": ti, "id": strOf(blk, "id"), "type": "function",
				"function": map[string]any{"name": strOf(blk, "name"), "arguments": ""},
			}}}, nil)
		}
	case "content_block_delta":
		d, _ := j["delta"].(map[string]any)
		return c.blockDelta(intOf(j, "index"), d)
	case "message_delta":
		if d, ok := j["delta"].(map[string]any); ok {
			c.stopReason = strOf(d, "stop_reason")
		}
		if u, ok := j["usage"].(map[string]any); ok {
			if v := firstInt(u, "output_tokens"); v > 0 {
				c.outTokens = v
			}
		}
	case "message_stop":
		return c.closeChunk()
	case "error":
		e, _ := j["error"].(map[string]any)
		msg := strOf(e, "message")
		if msg == "" {
			msg = "Anthropic 上游返回错误"
		}
		c.errMsg = msg
	}
	return ""
}

// blockDelta 处理 content_block_delta：text / thinking / tool input_json
func (c *AnthropicChatStreamConverter) blockDelta(bi int, d map[string]any) string {
	switch strOf(d, "type") {
	case "text_delta":
		if t := strOf(d, "text"); t != "" {
			return c.chunk(map[string]any{"content": t}, nil)
		}
	case "thinking_delta":
		if t := strOf(d, "thinking"); t != "" {
			return c.chunk(map[string]any{"reasoning_content": t}, nil)
		}
	case "input_json_delta":
		ti, ok := c.toolBlocks[bi]
		if !ok {
			return ""
		}
		if pj := strOf(d, "partial_json"); pj != "" {
			return c.chunk(map[string]any{"tool_calls": []any{map[string]any{
				"index": ti, "function": map[string]any{"arguments": pj},
			}}}, nil)
		}
	}
	return ""
}

// chatFinish Anthropic stop_reason → chat finish_reason（漏报 stop_reason 但开过工具时兜底）
func (c *AnthropicChatStreamConverter) chatFinish() string {
	if c.stopReason == "" {
		if c.sawTool {
			return "tool_calls"
		}
		return "stop"
	}
	return AnthropicStopToChat(c.stopReason)
}

// closeChunk 收尾帧（带 usage）+ [DONE]
func (c *AnthropicChatStreamConverter) closeChunk() string {
	c.finished = true
	return c.chunk(map[string]any{}, c.chatFinish(), c.usageMap()) + "data: [DONE]\n\n"
}
