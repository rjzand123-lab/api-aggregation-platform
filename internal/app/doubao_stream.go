// 豆包：上游帧流 → OpenAI chat SSE 的转换器（protocol=doubao）。
// 豁免：211 行（200 目标线之上，240 死线之下）。原因：DoubaoStreamConverter 的 Feed/handle/flushDelta/emitPending/chunk/Finish 是同一条帧流转换链，buf 与 pending 状态在相邻步骤间传递；拆开要导出一批内部字段。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// 上游事件（字节跳动三行帧）：
//
//	SSE_ACK           会话建链确认（conversation_id / question_id）
//	FULL_MSG_NOTIFY   全量消息通知（元信息）
//	STREAM_MSG_NOTIFY **首字在这里**，不是 chunk
//	STREAM_CHUNK      增量补丁（递归找块）
//	CHUNK_DELTA       任务模式裸增量 {text, id}
//	SSE_REPLY_END     唯一的正常结束标志
//	STREAM_ERROR      业务错误帧 {error_code, error_msg}
//
// 三个必须照做的细节（每一个都会造成「看起来成功、实际内容错」）：
//
//  1. **首字在 STREAM_MSG_NOTIFY**。只读 chunk 会丢掉每条回复的第一个字符
//     （「1+1等于2。」变成「+1等于2。」），且没有任何错误。
//  2. **结束只认 SSE_REPLY_END**。读到 EOF 但没见到它 = 流被截断，必须报错
//     而不是当成功收尾。
//  3. **上游不给 token 用量**。usage 只能本地估算，不能假装上游报了。
package app

import (
	"encoding/json"
	"strings"
)

// DoubaoStreamConverter 豆包帧流 → OpenAI chat SSE
type DoubaoStreamConverter struct {
	buf     string
	id      string
	created int64
	model   string

	scanner *doubaoBlockScanner

	// notifyText 是 STREAM_MSG_NOTIFY 里的首段文本；
	// chunkText 是后续 chunk 累积的文本。
	//
	// 分开记是必须的：chunk 可能是**累积式**（已含 notify 那段），
	// 也可能是增量式。拼接规则见 doubaoAssemble。
	notifyText string
	chunkText  string

	emittedText      string // 已发给客户端的正文（用于算增量）
	emittedReasoning string // 已发给客户端的思考

	conversationID string
	sawEnd         bool
	finished       bool
	errCode        int
	errMsg         string
}

// NewDoubaoStreamConverter 构造转换器
func NewDoubaoStreamConverter(modelHint string) *DoubaoStreamConverter {
	return &DoubaoStreamConverter{
		id:      "chatcmpl-doubao-" + randomHex(16),
		created: nowMs() / 1000,
		model:   modelHint,
		scanner: newDoubaoBlockScanner(),
	}
}

// Feed 喂入一段上游文本，返回要发给客户端的 SSE 文本（可能为空）
//
// 按累积缓冲切帧：一次 Feed 可能切出 0..n 个完整帧，尾巴留到下次。
func (c *DoubaoStreamConverter) Feed(chunk string) string {
	if c.finished {
		return ""
	}
	// 缓冲上限：上游持续吐不含空行的字节流时不得无界累积（见 stream_limits.go）。
	if c.doubaoBufOverflow(chunk) {
		return ""
	}
	c.buf += chunk
	frames, rest := doubaoParseFrames(c.buf)
	c.buf = rest

	var out strings.Builder
	for _, f := range frames {
		out.WriteString(c.handle(f))
	}
	return out.String()
}

// handle 处理单帧
func (c *DoubaoStreamConverter) handle(f doubaoFrame) string {
	payload := doubaoJSON(f.Data)

	switch f.Event {
	case "SSE_ACK":
		// 记录会话 id：本协议不复用，但落日志便于排查
		if m, ok := payload.(map[string]any); ok {
			if ack, ok := m["ack_client_meta"].(map[string]any); ok {
				c.conversationID = strings.TrimSpace(strOf(ack, "conversation_id"))
			}
		}
		return ""

	case "STREAM_ERROR":
		// 业务错误帧：HTTP 层仍是 200，错误只在这里。
		// 710022004 = 人机验证风控，重试只会更严，必须原样上报。
		if m, ok := payload.(map[string]any); ok {
			c.errCode = intOf(m, "error_code")
			c.errMsg = strings.TrimSpace(strOf(m, "error_msg"))
		}
		if c.errMsg == "" {
			c.errMsg = "豆包上游返回错误"
		}
		return ""

	case "SSE_REPLY_END":
		c.sawEnd = true
		return ""

	case "STREAM_MSG_NOTIFY":
		// 首字在这里
		if m, ok := payload.(map[string]any); ok {
			res := c.scanner.Feed(m["content"])
			// 首段文本先记下，由 emitPending 统一发出
			c.notifyText += res.Text
		}
		return c.emitPending()

	case "STREAM_CHUNK", "CHUNK_DELTA", "FULL_MSG_NOTIFY":
		res := c.scanner.Feed(payload)
		c.chunkText += res.Text
		return c.flushDelta(res)
	}
	return ""
}

// flushDelta 把本次新增的正文/思考直接发出去
//
// 这里不再走「拼完整文本再算增量」：块扫描器已经逐块累加，
// 每次 Feed 的返回值就是净增量。
func (c *DoubaoStreamConverter) flushDelta(res doubaoBlockResult) string {
	var b strings.Builder
	if res.Reasoning != "" {
		b.WriteString(c.chunk(map[string]any{"reasoning_content": res.Reasoning}))
	}
	if res.Text != "" {
		b.WriteString(c.chunk(map[string]any{"content": res.Text}))
	}
	return b.String()
}

// emitPending 把 STREAM_MSG_NOTIFY 的首段文本发出去
func (c *DoubaoStreamConverter) emitPending() string {
	delta := c.notifyText
	if delta == "" {
		return ""
	}
	c.notifyText = ""
	return c.chunk(map[string]any{"content": delta})
}

// chunk 构造一条 OpenAI chat.completion.chunk SSE 文本
func (c *DoubaoStreamConverter) chunk(delta map[string]any) string {
	frame := map[string]any{
		"id":      c.id,
		"object":  "chat.completion.chunk",
		"created": c.created,
		"model":   c.model,
		"choices": []any{
			map[string]any{"index": 0, "delta": delta, "finish_reason": nil},
		},
	}
	raw, err := json.Marshal(frame)
	if err != nil {
		return ""
	}
	return "data: " + string(raw) + "\n\n"
}

// Finish 收尾：补末帧与 [DONE]
//
// 结束标志缺失（没见到 SSE_REPLY_END）时**仍然发末帧**——客户端已经收到了
// 半条内容，不给收尾会让它卡住或报解析错误。截断的事实由 SSEError()
// 上报给网关，由调用方决定是否标记失败。
func (c *DoubaoStreamConverter) Finish() string {
	if c.finished {
		return ""
	}
	c.finished = true

	var b strings.Builder
	finish := "stop"
	if c.errMsg != "" {
		finish = "stop"
	}
	frame := map[string]any{
		"id":      c.id,
		"object":  "chat.completion.chunk",
		"created": c.created,
		"model":   c.model,
		"choices": []any{
			map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": finish},
		},
	}
	raw, err := json.Marshal(frame)
	if err == nil {
		b.WriteString("data: " + string(raw) + "\n\n")
	}
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

// 错误诊断与用量估算见 doubao_stream_meta.go
