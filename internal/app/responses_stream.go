// OpenAI Responses 流式输出转换：chat SSE → responses 事件流
//
// 对应 PHP common/responses-stream.php 的 responses_stream()。
//
// 事件序列（与 PHP 逐字节同序）：
//
//	response.created
//	→ response.output_item.added（message 项）
//	→ response.content_part.added
//	→ [response.output_item.added（reasoning 项，仅当有思考内容）]
//	→ response.reasoning_summary_text.delta × N
//	→ response.output_text.delta × N
//	→ 收尾：output_text.done → content_part.done → output_item.done
//	        → response.completed → response.done → data: [DONE]
//
// 设计要点（都是 PHP 里踩过的坑）：
//   - created/added 是**懒发**的：首个 delta 到达时才发，且只发一次。
//   - reasoning 项与 message 项都用 output_index=0（PHP 就是这么写的）——
//     这里刻意保持一致，不要"修正"成 0/1，否则前端按 index 取内容会错位。
//   - 收尾事件里的 output_index 用 count(finalItems)-1：有 reasoning 时是 1，
//     没有时是 0。这与前面的 added 事件不一致，但那是 PHP 的原样行为。
//   - 收尾用累积的全文（fullText/fullReason），不是最后一帧的增量。
package app

import (
	"encoding/json"
	"strings"
	"time"
)

// responsesStreamState Responses 转换器的流状态
type responsesStreamState struct {
	buf         string
	started     bool
	tailSent    bool
	responseID  string
	reasoningID string
	outputID    string
	seq         int
	fullText    string
	fullReason  string
	reasonAdded bool
}

// ResponsesStreamConverter chat SSE → responses SSE 的流式转换器
type ResponsesStreamConverter struct {
	st responsesStreamState
}

// NewResponsesStreamConverter 创建转换器
func NewResponsesStreamConverter() *ResponsesStreamConverter {
	return &ResponsesStreamConverter{
		st: responsesStreamState{
			responseID:  "resp_" + randomHex(16),
			reasoningID: "rsn_" + randomHex(16),
			outputID:    "msg_" + randomHex(16),
		},
	}
}

// Feed 喂入一段上游原始字节，返回要写给客户端的事件流文本
func (c *ResponsesStreamConverter) Feed(chunk string) string {
	c.st.buf += chunk
	var out strings.Builder
	for {
		pos := strings.Index(c.st.buf, "\n\n")
		if pos < 0 {
			break
		}
		raw := c.st.buf[:pos]
		c.st.buf = c.st.buf[pos+2:]

		data := responsesParseData(raw)
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			c.finish(&out)
			// PHP 在这里 return 掉剩余缓冲（[DONE] 之后的内容一律丢弃）
			c.st.buf = ""
			break
		}
		c.handleDelta(data, &out)
	}
	return out.String()
}

// Finish 流结束时调用：冲刷残留缓冲并补收尾事件
//
// 上游没发 [DONE] 就断流时，必须补收尾事件，否则客户端一直挂起。
func (c *ResponsesStreamConverter) Finish() string {
	var out strings.Builder
	if rest := strings.TrimSpace(c.st.buf); rest != "" {
		if data := responsesParseData(rest); data != "" && data != "[DONE]" {
			c.handleDelta(data, &out)
		}
		c.st.buf = ""
	}
	c.finish(&out)
	return out.String()
}

// ---------------------------------------------------------------- 内部

// emit 输出一条 event+data 双行 SSE 帧
func responsesEmit(out *strings.Builder, event string, data map[string]any) {
	out.WriteString("event: " + event + "\n")
	out.WriteString("data: " + mustJSONLine(data) + "\n\n")
}

// responsesParseData 从一帧原始文本里取 data 行的内容
func responsesParseData(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "data:") {
			return strings.TrimSpace(line[5:])
		}
	}
	return ""
}

// responsesResponseObj 构造 responses 响应对象
//
// model 固定空串：PHP 的 responses_response_obj() 不填 model，
// 客户端以 output 内容为准。保持一致避免契约漂移。
func responsesResponseObj(id, status string, output []any) map[string]any {
	if output == nil {
		output = []any{}
	}
	return map[string]any{
		"id":         id,
		"object":     "response",
		"created_at": time.Now().Unix(),
		"status":     status,
		"model":      "",
		"output":     output,
	}
}

// started 发出开头三件套：created + output_item.added + content_part.added
func (c *ResponsesStreamConverter) startedEvents(out *strings.Builder) {
	responsesEmit(out, "response.created", map[string]any{
		"type":     "response.created",
		"response": responsesResponseObj(c.st.responseID, "in_progress", nil),
	})
	responsesEmit(out, "response.output_item.added", map[string]any{
		"type":         "response.output_item.added",
		"output_index": 0,
		"item_id":      c.st.outputID,
		"item": map[string]any{
			"id":      c.st.outputID,
			"type":    "message",
			"role":    "assistant",
			"status":  "in_progress",
			"content": []any{},
		},
	})
	responsesEmit(out, "response.content_part.added", map[string]any{
		"type":          "response.content_part.added",
		"item_id":       c.st.outputID,
		"output_index":  0,
		"content_index": 0,
		"part": map[string]any{
			"type":        "output_text",
			"text":        "",
			"annotations": []any{},
		},
	})
}

// reasoning 处理思考增量：首现时补发 reasoning 项声明
func (c *ResponsesStreamConverter) reasoning(delta string, out *strings.Builder) {
	if !c.st.reasonAdded {
		c.st.reasonAdded = true
		responsesEmit(out, "response.output_item.added", map[string]any{
			"type":         "response.output_item.added",
			"output_index": 0,
			"item_id":      c.st.reasoningID,
			"item": map[string]any{
				"id":      c.st.reasoningID,
				"type":    "reasoning",
				"summary": []any{},
			},
		})
	}
	c.st.fullReason += delta
	responsesEmit(out, "response.reasoning_summary_text.delta", map[string]any{
		"type":          "response.reasoning_summary_text.delta",
		"item_id":       c.st.reasoningID,
		"output_index":  0,
		"content_index": 0,
		"delta":         delta,
	})
}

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
