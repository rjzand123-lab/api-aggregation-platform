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

	if textDelta != "" {
		c.textDelta(textDelta, out)
	}
}

// textDelta 处理正文增量（message 项懒发 + 逐片输出）
func (c *ResponsesStreamConverter) textDelta(textDelta string, out *strings.Builder) {
	// message 项懒发：只有真的出现正文才声明。
	// 与 reasoning 项分开编号（见 responses_stream_items.go 的 index 常量），
	// 否则两者都占 0 时客户端会互相覆盖槽位、正文增量全部丢失。
	c.messageStart(out)
	c.st.seq++
	c.st.fullText += textDelta
	responsesEmit(out, "response.output_text.delta", map[string]any{
		"type":            "response.output_text.delta",
		"item_id":         c.st.outputID,
		"output_index":    messageIndex,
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

	finalItems, msgItem := c.finalOutput()
	// 收尾事件的 output_index 一律用项编号常量，**不用数组下标**
	// （两者的区别见 finalOutput 的注释）。
	c.emitMessageDone(out, msgItem)
	// 工具项收尾放在文本收尾之后：文本块先闭合，再逐个闭合工具块。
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
