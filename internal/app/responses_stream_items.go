// Responses 输出项声明：index 编号常量与 message / reasoning 项的懒发
//
// 拆分理由同 responses_stream_emit.go：补齐工具调用后主文件超 200 行。
package app

import (
	"strings"
)


// Responses 输出项编号（各类型固定占位，互不冲突）
//
// ## 为什么必须分开（2026-12-05 修，P0）
//
// 历史实现让 reasoning 与 message **都用 output_index=0**（注释说是「对齐 PHP」）。
// 但客户端（pi-ai / OpenAI SDK）按 output_index 建槽：
//
//	outputSlots.set(0, {type:"text"})      // message 项
//	outputSlots.set(0, {type:"thinking"})  // reasoning 项 —— 把 text 槽覆盖掉
//
// 于是后续 response.output_text.delta 走 getSlot(0,"text") 拿不到槽（现在 0 号是
// thinking），**全部正文增量被静默丢弃**。用户看到的是「模型只回了两三句话就
// 结束」，而网关侧 completion_tokens 正常、finish_reason 正常 —— 又一次全静默。
//
// 只在模型产出 reasoning_content 时发作（thinking 关闭时没有 reasoning 项，
// 槽不被覆盖，一切正常），所以极易被当成「偶发」。
//
// PHP 那份实现同样是错的：这里刻意**不**继续对齐它。
const (
	// messageIndex 正文项（客户端历史契约里就是 0，保持不动）
	messageIndex = 0
	// reasoningIndex 思考项：与正文项分开，避免槽位互相覆盖
	reasoningIndex = 1
	// toolBaseIndex 工具项起始（见 responses_stream_tool.go）
	toolBaseIndex = 10
)

// started 发出 response.created（消息项改为懒发，见 messageStart）
func (c *ResponsesStreamConverter) startedEvents(out *strings.Builder) {
	responsesEmit(out, "response.created", map[string]any{
		"type":     "response.created",
		"response": responsesResponseObj(c.st.responseID, "in_progress", nil),
	})
}

// messageStart 首个正文增量到达时声明 message 项（只发一次）
func (c *ResponsesStreamConverter) messageStart(out *strings.Builder) {
	if c.st.msgAdded {
		return
	}
	c.st.msgAdded = true
	responsesEmit(out, "response.output_item.added", map[string]any{
		"type":         "response.output_item.added",
		"output_index": messageIndex,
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
		"output_index":  messageIndex,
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
			"output_index": reasoningIndex,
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
		"output_index":  reasoningIndex,
		"content_index": 0,
		"delta":         delta,
	})
}
