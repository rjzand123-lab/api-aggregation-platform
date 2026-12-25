// OpenAI Responses 流式输出转换：chat SSE → responses 事件流
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"bytes"
	"encoding/json"
	"strings"
)

// responsesStreamState Responses 转换器的流状态
type responsesStreamState struct {
	buf         []byte // 未消费完的原始字节（[]byte+append，避免 += 反复整串复制）
	started     bool
	tailSent    bool
	responseID  string
	reasoningID string
	outputID    string
	seq         int
	fullText    string
	fullReason  string
	usage       *Usage
	estimate    func(*Usage) *Usage
	reasonAdded bool
	msgAdded    bool
	// 工具调用累积（见 responses_stream_part3.go）
	toolCalls map[int]*responsesToolCall
	toolOrder []int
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
			toolCalls:   make(map[int]*responsesToolCall),
		},
	}
}

// Feed 喂入一段上游原始字节，返回要写给客户端的事件流文本
func (c *ResponsesStreamConverter) Feed(chunk string) string {
	// []byte + append 累积，避免 st.buf += chunk 的整串复制；消费后
	// 把剩余字节 copy 回缓冲头部，不长期持有已消费前缀的底层数组。
	buf := append(c.st.buf, chunk...)
	start := 0
	var out strings.Builder
	done := false
	for {
		rel := bytes.Index(buf[start:], frameSepBytes)
		if rel < 0 {
			break
		}
		pos := start + rel
		raw := string(buf[start:pos])
		start = pos + 2

		data := responsesParseData(raw)
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			c.finish(&out)
			// PHP 在这里 return 掉剩余缓冲（[DONE] 之后的内容一律丢弃）
			done = true
			break
		}
		c.handleDelta(data, &out)
	}
	if done {
		c.st.buf = nil
	} else if start > 0 {
		c.st.buf = append(buf[:0], buf[start:]...)
	} else {
		c.st.buf = buf
	}
	return out.String()
}

// SetEstimate 设置收尾 usage 的本地缓存估算钩子（在输出 completed.usage 前调用）
func (c *ResponsesStreamConverter) SetEstimate(fn func(*Usage) *Usage) { c.st.estimate = fn }

// Usage 上游原始用量（计费/日志用）
func (c *ResponsesStreamConverter) Usage() *Usage { return c.st.usage }

// Finish 流结束时调用：冲刷残留缓冲并补收尾事件
//
// 上游没发 [DONE] 就断流时，必须补收尾事件，否则客户端一直挂起。
func (c *ResponsesStreamConverter) Finish() string {
	var out strings.Builder
	if rest := strings.TrimSpace(string(c.st.buf)); rest != "" {
		if data := responsesParseData(rest); data != "" && data != "[DONE]" {
			c.handleDelta(data, &out)
		}
		c.st.buf = nil
	}
	c.finish(&out)
	return out.String()
}

// ---- 合并自 responses_stream_part2.go ----

// 本文件由 responses_stream.go 按职责拆分而来（原文件超 200 行硬上限）。

// handleDelta 处理一帧 chat 增量的 data 内容
func (c *ResponsesStreamConverter) handleDelta(data string, out *strings.Builder) {
	var j map[string]any
	if json.Unmarshal([]byte(data), &j) != nil {
		return
	}
	// usage 帧（choices 常为空数组）：先收集真实用量，收尾时再按展示值下发。
	if u, ok := j["usage"].(map[string]any); ok {
		usage := ExtractUsageTokens(u)
		c.st.usage = &usage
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
	if c.st.usage != nil {
		u := c.st.usage
		if c.st.estimate != nil {
			if d := c.st.estimate(u); d != nil {
				u = d
			}
		}
		usage := map[string]any{
			"input_tokens":  u.Prompt,
			"output_tokens": u.Completion,
			"total_tokens":  u.Total,
		}
		if u.Cached > 0 {
			usage["input_tokens_details"] = map[string]any{"cached_tokens": u.Cached}
		}
		completed["usage"] = usage
	}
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
