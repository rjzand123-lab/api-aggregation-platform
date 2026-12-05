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
	toolCalls, _ := delta["tool_calls"].([]any)

	if !c.st.started {
		c.st.started = true
		c.startedEvents(out)
	}

	if reasonDelta != "" {
		c.reasoning(reasonDelta, out)
	}

	// 工具调用是 Responses 协议的一等输出项，必须转成 function_call 事件，
	// 否则 agent 客户端只拿到纯文本、拿不到任何工具调用（见 responses_stream_tool.go）。
	if len(toolCalls) > 0 {
		c.toolDelta(toolCalls, out)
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
	// message 项在 finalItems 里的位置：工具项会追加在它之后，
	// 因此不能再用 len(finalItems)-1 取（那会取到工具项，
	// 把 message 的 done 事件错发成工具项，客户端的文本块永远收不到收尾）。
	msgIdx := len(finalItems) - 1

	responsesEmit(out, "response.output_text.done", map[string]any{
		"type":          "response.output_text.done",
		"item_id":       c.st.outputID,
		"output_index":  msgIdx,
		"content_index": 0,
		"text":          c.st.fullText,
	})
	responsesEmit(out, "response.content_part.done", map[string]any{
		"type":          "response.content_part.done",
		"item_id":       c.st.outputID,
		"output_index":  msgIdx,
		"content_index": 0,
		"part": map[string]any{
			"type":        "output_text",
			"text":        c.st.fullText,
			"annotations": []any{},
		},
	})
	responsesEmit(out, "response.output_item.done", map[string]any{
		"type":         "response.output_item.done",
		"output_index": msgIdx,
		"item":         finalItems[msgIdx],
	})
	// 工具项收尾（function_call_arguments.done + output_item.done）放在文本
	// 收尾之后：文本块先闭合，再逐个闭合工具块，与 Responses 的项序一致。
	// 工具项还必须并进最终 output——response.completed 里的 output 是客户端
	// 校验/补齐工具调用的最后依据（见 responses_stream_tool.go）。
	finalItems = append(finalItems, c.toolItems(out)...)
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
