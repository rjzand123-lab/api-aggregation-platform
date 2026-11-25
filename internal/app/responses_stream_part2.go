// 本文件由 responses_stream.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"encoding/json"
	"strings"
)

// handleDelta 处理一帧 chat 增量的 data 内容
func (c *ResponsesStreamConverter) handleDelta(data string, out *strings.Builder) {
	var j map[string]any
	if json.Unmarshal([]byte(data), &j) != nil {
		return
	}
	ch := firstChoice(j)
	if ch == nil {
		return
	}
	delta, ok := ch["delta"].(map[string]any)
	if !ok {
		return
	}

	textDelta, _ := delta["content"].(string)
	reasonDelta, _ := delta["reasoning_content"].(string)

	if !c.st.started {
		c.st.started = true
		c.startedEvents(out)
	}

	if reasonDelta != "" {
		c.reasoning(reasonDelta, out)
	}

	if textDelta == "" {
		return
	}
	c.st.seq++
	c.st.fullText += textDelta
	responsesEmit(out, "response.output_text.delta", map[string]any{
		"type":            "response.output_text.delta",
		"item_id":         c.st.outputID,
		"output_index":    0,
		"content_index":   0,
		"sequence_number": c.st.seq,
		"delta":           textDelta,
	})
}

// finish 收尾：done 系列事件 + [DONE]
func (c *ResponsesStreamConverter) finish(out *strings.Builder) {
	if c.st.tailSent {
		return
	}
	c.st.tailSent = true

	finalItems := make([]any, 0, 2)
	if c.st.fullReason != "" {
		finalItems = append(finalItems, map[string]any{
			"id":   c.st.reasoningID,
			"type": "reasoning",
			"summary": []any{
				map[string]any{"type": "summary_text", "text": c.st.fullReason},
			},
		})
	}
	finalItems = append(finalItems, map[string]any{
		"id":     c.st.outputID,
		"type":   "message",
		"role":   "assistant",
		"status": "completed",
		"content": []any{
			map[string]any{"type": "output_text", "text": c.st.fullText, "annotations": []any{}},
		},
	})
	lastIdx := len(finalItems) - 1

	responsesEmit(out, "response.output_text.done", map[string]any{
		"type":          "response.output_text.done",
		"item_id":       c.st.outputID,
		"output_index":  lastIdx,
		"content_index": 0,
		"text":          c.st.fullText,
	})
	responsesEmit(out, "response.content_part.done", map[string]any{
		"type":          "response.content_part.done",
		"item_id":       c.st.outputID,
		"output_index":  lastIdx,
		"content_index": 0,
		"part": map[string]any{
			"type":        "output_text",
			"text":        c.st.fullText,
			"annotations": []any{},
		},
	})
	responsesEmit(out, "response.output_item.done", map[string]any{
		"type":         "response.output_item.done",
		"output_index": lastIdx,
		"item":         finalItems[lastIdx],
	})
	completed := responsesResponseObj(c.st.responseID, "completed", finalItems)
	responsesEmit(out, "response.completed", map[string]any{
		"type":     "response.completed",
		"response": completed,
	})
	responsesEmit(out, "response.done", map[string]any{
		"type":     "response.done",
		"response": completed,
	})
	out.WriteString("data: [DONE]\n\n")
}
