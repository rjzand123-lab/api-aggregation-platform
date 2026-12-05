// Responses 收尾事件的分步实现（从 responses_stream_part2.go 拆出）
//
// 拆分理由（2026-12-05）：补齐工具调用后 finish 涨到 81 行，超过函数
// 目标线 50 行。「拼最终 output 数组」与「逐项发 done 事件」是两件事，
// 拆开后 finish 只负责编排顺序。
package app

import (
	"strings"
)

// finalOutput 拼出 response.completed 的 output 数组
//
// ## 顺序 vs 编号（这是两个不同的东西，混用过一次就是线上事故）
//
//	output_index  事件的编号，客户端按它建槽：
//	              reasoning=1 / message=0 / function_call=10+
//	数组位置      completed.output 的下标，必须按**真实发生顺序**
//
// 旧实现把收尾事件的 output_index 发成数组下标：reasoning 存在时 message
// 在数组里是第 2 个，于是 message 的 done 事件发了 output_index=1，
// 正好撞上 reasoning 的 1 号槽 —— 客户端 getSlot(1,"text") 拿到 thinking 槽，
// 正文的 done 被丢弃。
//
// 返回最终项列表与 message 项本身（后者供 emitMessageDone 复用，
// 避免重新构造一遍导致两份内容漂移）。
func (c *ResponsesStreamConverter) finalOutput() ([]any, map[string]any) {
	items := make([]any, 0, 2)
	if c.st.fullReason != "" {
		items = append(items, map[string]any{
			"id":   c.st.reasoningID,
			"type": "reasoning",
			"summary": []any{
				map[string]any{"type": "summary_text", "text": c.st.fullReason},
			},
		})
	}
	msgItem := map[string]any{
		"id":     c.st.outputID,
		"type":   "message",
		"role":   "assistant",
		"status": "completed",
		"content": []any{
			map[string]any{"type": "output_text", "text": c.st.fullText, "annotations": []any{}},
		},
	}
	// message 项只在真的声明过时才进收尾（messageStart 懒发）：
	// 纯工具调用、无正文的响应不该凭空多出一个空 message 块。
	if c.st.msgAdded {
		items = append(items, msgItem)
	}
	return items, msgItem
}

// emitMessageDone 发正文的收尾三件套（output_text.done / content_part.done / output_item.done）
//
// 三项都用 messageIndex（项编号），不是数组下标 —— 理由见 finalOutput。
// 没声明过 message 项时只发前两个：客户端对未声明的块不会建槽，
// 补 done 反而可能触发「收到未开始的块」告警。
func (c *ResponsesStreamConverter) emitMessageDone(out *strings.Builder, msgItem map[string]any) {
	responsesEmit(out, "response.output_text.done", map[string]any{
		"type":          "response.output_text.done",
		"item_id":       c.st.outputID,
		"output_index":  messageIndex,
		"content_index": 0,
		"text":          c.st.fullText,
	})
	responsesEmit(out, "response.content_part.done", map[string]any{
		"type":          "response.content_part.done",
		"item_id":       c.st.outputID,
		"output_index":  messageIndex,
		"content_index": 0,
		"part": map[string]any{
			"type":        "output_text",
			"text":        c.st.fullText,
			"annotations": []any{},
		},
	})
	if c.st.msgAdded {
		responsesEmit(out, "response.output_item.done", map[string]any{
			"type":         "response.output_item.done",
			"output_index": messageIndex,
			"item":         msgItem,
		})
	}
}
