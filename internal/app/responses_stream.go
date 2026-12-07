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
	"bytes"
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
