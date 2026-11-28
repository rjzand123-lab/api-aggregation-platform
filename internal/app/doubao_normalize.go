// 豆包：非流式响应归一（上游恒为帧流，非流式必须自己聚合）。
//
// 为什么不能复用通用的 AggregateChatSSE：它只认 `data:` 行，而豆包上游
// 是 id:/event:/data: 三行帧，通用聚合器会**聚出空内容**（然后被当成
// 「上游返回了奇怪东西」原样透传给客户端）。
//
// 关联：response_normalize.go（调用方 NormalizeNonStream）。
package app

import (
	"encoding/json"
	"strings"
)

// DoubaoCompletionFromFrames 把整段豆包帧流聚合成 chat.completion
//
// 返回 nil 表示没聚合出任何内容（调用方应保留原始响应体，
// 以免把「上游确实返回了奇怪东西」伪装成空成功）。
func DoubaoCompletionFromFrames(raw, model string) []byte {
	scanner := newDoubaoBlockScanner()
	sawAny := false
	errMsg := ""
	errCode := 0
	sawEnd := false

	// 整段文本一次切帧；尾巴（未成帧）在非流式场景里也参与扫描，
	// 因为非流式响应已经是完整 body，不存在「等下一批」的问题。
	frames, rest := doubaoParseFrames(raw)
	if strings.TrimSpace(rest) != "" {
		frames = append(frames, doubaoFrame{Data: rest})
	}

	for _, f := range frames {
		payload := doubaoJSON(f.Data)
		switch f.Event {
		case "STREAM_ERROR":
			if m, ok := payload.(map[string]any); ok {
				errCode = intOf(m, "error_code")
				errMsg = strings.TrimSpace(strOf(m, "error_msg"))
			}
		case "SSE_REPLY_END":
			sawEnd = true
		}
		if payload != nil {
			sawAny = true
			scanner.Feed(payload)
		}
	}

	// 业务错误帧优先：上游用 200 + STREAM_ERROR 表达限流/会话失效，
	// 把它当正常 completion 会让客户端拿到空回复。
	if errMsg != "" {
		return doubaoErrorBody(errCode, errMsg)
	}
	if !sawAny || (!sawEnd && scanner.answer.Len() == 0 && scanner.reasoning.Len() == 0) {
		return nil
	}

	text := strings.TrimSpace(scanner.answer.String())
	if text == "" && len(scanner.images) == 0 {
		return nil
	}
	// 生图：把图片以 Markdown 形式放进正文，客户端可直接渲染
	if len(scanner.images) > 0 {
		var b strings.Builder
		b.WriteString(text)
		for _, u := range scanner.images {
			if b.Len() > 0 {
				b.WriteString("\n\n")
			}
			b.WriteString("![image](")
			b.WriteString(u)
			b.WriteString(")")
		}
		text = b.String()
	}

	msg := map[string]any{"role": "assistant", "content": text}
	if r := strings.TrimSpace(scanner.reasoning.String()); r != "" {
		msg["reasoning_content"] = r
	}
	n := doubaoEstimateTokens(text)
	completion := map[string]any{
		"id":      "chatcmpl-doubao-" + randomHex(16),
		"object":  "chat.completion",
		"created": nowMs() / 1000,
		"model":   model,
		"choices": []any{
			map[string]any{
				"index":         0,
				"message":       msg,
				"finish_reason": "stop",
			},
		},
		// Prompt 留 0：上游不报用量，0 表示「未知」
		"usage": map[string]any{
			"prompt_tokens":     0,
			"completion_tokens": n,
			"total_tokens":      n,
		},
	}
	raw2, err := json.Marshal(completion)
	if err != nil {
		return nil
	}
	return raw2
}

// doubaoErrorBody 把业务错误帧归一成 OpenAI error 信封
func doubaoErrorBody(code int, msg string) []byte {
	text := msg
	switch code {
	case 710022004:
		text = "豆包上游触发人机验证风控（710022004）：请到豆包网页完成一次滑块验证后再试"
	case 710012001:
		text = "豆包会话已失效（710012001）：请重新扫码登录并更新 Cookie"
	case 710020202:
		text = "豆包上游拒绝请求（710020202）：会话失效或请求体超过 256KB"
	}
	out, err := json.Marshal(map[string]any{
		"error": map[string]any{
			"message": text,
			"type":    "doubao_error",
			// code 统一为字符串：与 httpsrv 的错误信封同类型，
			// 避免同一个 JSON 字段在不同路径下类型不一致（客户端强类型解析会失败）。
			"code": itoa(code),
		},
	})
	if err != nil {
		return nil
	}
	return out
}
