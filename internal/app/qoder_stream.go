// Qoder 对话块的流式输出（OpenAI chat chunk 形状，protocol=qoder 专用）。
//
// 上游响应是 SSE：data 里套一层 JSON 信封 `{"statusCodeValue":200,"body":"..."}`，
// body 是字符串（也可能是对象）。这里按 \n\n 找帧边界，两层解包后转成
// OpenAI chat SSE；业务错误（信封 statusCodeValue != 200）写 streamErr。
package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// QoderEvent 解一层 Qoder 信封后的结果
type QoderEvent struct {
	Kind    string // chunk / done / error / ignore
	Chunk   map[string]any
	Code    int
	Message string
}

// qoderStrAny 把任意值转字符串（PHP 的 (string) 语义）
func qoderStrAny(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// QoderUnwrapEvent 解开一层 Qoder 信封
func QoderUnwrapEvent(raw string) QoderEvent {
	text := strings.TrimSpace(raw)
	if text == "" {
		return QoderEvent{Kind: "ignore"}
	}
	if text == "[DONE]" {
		return QoderEvent{Kind: "done"}
	}
	if text == "[NOT_EXCEED_QUOTA]" || strings.HasPrefix(text, "[NOTIFICATIONS]") {
		return QoderEvent{Kind: "ignore"}
	}
	if strings.HasPrefix(text, "[EXCEED_QUOTA]") {
		return QoderEvent{Kind: "error", Code: 429, Message: "Qoder 额度已用尽（EXCEED_QUOTA）"}
	}
	var env map[string]any
	if json.Unmarshal([]byte(text), &env) != nil || env == nil {
		return QoderEvent{Kind: "ignore"}
	}
	if _, hasCode := env["statusCodeValue"]; hasCode {
		body, hasBody := env["body"]
		if !hasBody {
			return QoderEvent{Kind: "ignore"}
		}
		code := firstInt(env, "statusCodeValue")
		if code != 200 {
			detail := ""
			if s, ok := body.(string); ok {
				detail = s
			} else if b, err := json.Marshal(body); err == nil {
				detail = string(b)
			}
			return QoderEvent{
				Kind:    "error",
				Code:    code,
				Message: "Qoder 上游 " + Itoa(code) + "：" + TruncRunes(detail, 300),
			}
		}
		if inner, ok := body.(map[string]any); ok {
			return QoderEvent{Kind: "chunk", Chunk: inner}
		}
		inner := strings.TrimSpace(qoderStrAny(body))
		if inner == "" {
			return QoderEvent{Kind: "ignore"}
		}
		if inner == "[DONE]" {
			return QoderEvent{Kind: "done"}
		}
		if strings.HasPrefix(inner, "[") {
			return QoderEvent{Kind: "ignore"} // 其余控制哨兵
		}
		var chunk map[string]any
		if json.Unmarshal([]byte(inner), &chunk) == nil && chunk != nil {
			return QoderEvent{Kind: "chunk", Chunk: chunk}
		}
		return QoderEvent{Kind: "ignore"}
	}
	if _, ok := env["choices"].([]any); ok {
		return QoderEvent{Kind: "chunk", Chunk: env}
	}
	return QoderEvent{Kind: "ignore"}
}

// qoderFrameData 取一个 SSE 帧里的 data 内容（多行 data 用换行拼接）
func qoderFrameData(frame string) string {
	lines := make([]string, 0, 4)
	for _, line := range strings.Split(strings.ReplaceAll(frame, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "data:") {
			lines = append(lines, strings.TrimLeft(line[5:], " "))
		}
	}
	return strings.Join(lines, "\n")
}

// QoderStreamConverter 流式转换器：Qoder SSE → OpenAI chat SSE
type QoderStreamConverter struct {
	buf       string
	streamErr string
	// usage 流里出现过的最后一次用量（Qoder 带的是累计值，取最新即可）
	usage map[string]any
}

// NewQoderStreamConverter 构造转换器
func NewQoderStreamConverter() *QoderStreamConverter { return &QoderStreamConverter{} }

// Feed 喂一块数据，返回要发给客户端的 SSE 文本
func (c *QoderStreamConverter) Feed(chunk string) string {
	if c.qoderBufOverflow(chunk) {
		return ""
	}
	c.buf += chunk
	out := strings.Builder{}
	for {
		pos := strings.Index(c.buf, "\n\n")
		if pos < 0 {
			break
		}
		data := qoderFrameData(c.buf[:pos])
		c.buf = c.buf[pos+2:]
		if data == "" {
			continue
		}
		ev := QoderUnwrapEvent(data)
		switch ev.Kind {
		case "chunk":
			if u, ok := ev.Chunk["usage"].(map[string]any); ok && len(u) > 0 {
				c.usage = u
			}
			if b, err := json.Marshal(ev.Chunk); err == nil {
				out.WriteString("data: ")
				out.Write(b)
				out.WriteString("\n\n")
			}
		case "done":
			out.WriteString("data: [DONE]\n\n")
		case "error":
			msg := ev.Message
			if msg == "" {
				msg = "Qoder 上游返回错误"
			}
			c.streamErr = msg
			return out.String()
		}
	}
	return out.String()
}

// SSEError 上游业务错误文案
func (c *QoderStreamConverter) SSEError() string { return c.streamErr }

// Usage 本次流里观察到的用量（可能为 nil）
func (c *QoderStreamConverter) Usage() map[string]any { return c.usage }

// qoderBufOverflow 追加 chunk 会超出 4MB 缓冲上限时清空并报错
func (c *QoderStreamConverter) qoderBufOverflow(chunk string) bool {
	if len(c.buf)+len(chunk) <= streamMaxBufBytes {
		return false
	}
	cur := len(c.buf)
	c.streamErr = "上游流缓冲超过 4MB 仍无完整帧，已终止该请求"
	c.buf = ""
	log.Printf("qoder: 流缓冲超限（已有 %d 字节 + 新到 %d 字节 > %d），终止请求", cur, len(chunk), streamMaxBufBytes)
	return true
}

// qoderMergeChunk 合并一个 chunk 到聚合器（非流式用）：正文/思考链/tool_calls/用量
func qoderMergeChunk(chunk map[string]any, acc map[string]any) {
	if v, ok := chunk["id"]; ok && v != nil {
		acc["id"] = qoderStrAny(v)
	}
	if v, ok := chunk["model"]; ok && v != nil {
		acc["model"] = qoderStrAny(v)
	}
	if v, ok := chunk["created"]; ok && v != nil {
		acc["created"] = firstInt(chunk, "created")
	}
	if u, ok := chunk["usage"].(map[string]any); ok {
		// Qoder 的 usage 是累计值：新值覆盖旧值，但 0 不抹掉已知正值
		cur, _ := acc["usage"].(map[string]any)
		merged := map[string]any{}
		for k, v := range cur {
			merged[k] = v
		}
		for k, v := range u {
			if f, ok := toFloat(v); ok && f == 0 {
				if old, ok2 := toFloat(merged[k]); ok2 && old > 0 {
					continue
				}
			}
			merged[k] = v
		}
		acc["usage"] = merged
	}
	choices, ok := chunk["choices"].([]any)
	if !ok || len(choices) == 0 {
		return
	}
	choice, ok := choices[0].(map[string]any)
	if !ok {
		return
	}
	delta, _ := choice["delta"].(map[string]any)
	for _, k := range []string{"content", "reasoning_content"} {
		if v, ok := delta[k].(string); ok && v != "" {
			acc[k] = qoderStrAny(acc[k]) + v
		}
	}
	if tcs, ok := delta["tool_calls"].([]any); ok {
		calls, _ := acc["tool_calls"].([]any)
		for i, raw := range tcs {
			tc, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			idx := qoderToolSlotIndex(tc, i, len(calls))
			if idx < 0 {
				continue
			}
			for len(calls) <= idx {
				calls = append(calls, map[string]any{
					"id": "", "type": "function",
					"function": map[string]any{"name": "", "arguments": ""},
				})
			}
			slot, _ := calls[idx].(map[string]any)
			fn, _ := slot["function"].(map[string]any)
			if v, ok := tc["id"]; ok {
				slot["id"] = qoderStrAny(slot["id"]) + qoderStrAny(v)
			}
			if f, ok := tc["function"].(map[string]any); ok {
				if v, ok := f["name"]; ok {
					fn["name"] = qoderStrAny(fn["name"]) + qoderStrAny(v)
				}
				if v, ok := f["arguments"]; ok {
					fn["arguments"] = qoderStrAny(fn["arguments"]) + qoderStrAny(v)
				}
			}
		}
		acc["tool_calls"] = calls
	}
	if fr := strOf(choice, "finish_reason"); fr != "" {
		acc["finish_reason"] = fr
	}
}

// QoderCompletionFromSSE 非流式：把整段 Qoder SSE 聚合成一个 chat.completion JSON 字符串
func QoderCompletionFromSSE(raw string) string {
	acc := map[string]any{
		"id": "", "model": "", "created": time.Now().Unix(), "usage": nil,
		"content": "", "reasoning_content": "", "tool_calls": []any{}, "finish_reason": "stop",
	}
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	errMsg := ""
	for _, frame := range strings.Split(normalized, "\n\n") {
		if strings.TrimSpace(frame) == "" {
			continue
		}
		ev := QoderUnwrapEvent(qoderFrameData(frame))
		if ev.Kind == "done" {
			break
		}
		if ev.Kind == "error" {
			errMsg = ev.Message
			if errMsg == "" {
				errMsg = "Qoder 上游返回错误"
			}
			break
		}
		if ev.Kind == "chunk" {
			qoderMergeChunk(ev.Chunk, acc)
		}
	}
	if errMsg != "" {
		// 上游把业务错误藏在 HTTP 200 的信封里；非流式也必须让客户端看见
		b, _ := json.Marshal(map[string]any{
			"error": map[string]any{
				"message": errMsg, "type": "upstream_error", "code": "qoder_upstream",
			},
		})
		return string(b)
	}
	message := map[string]any{"role": "assistant", "content": qoderStrAny(acc["content"])}
	if rc := qoderStrAny(acc["reasoning_content"]); rc != "" {
		message["reasoning_content"] = rc
	}
	if calls, ok := acc["tool_calls"].([]any); ok && len(calls) > 0 {
		message["tool_calls"] = calls
	}
	id := "chatcmpl-" + sanitizeID(qoderStrAny(acc["id"]))
	if qoderStrAny(acc["id"]) == "" {
		id = "chatcmpl-" + randomHex(16)
	}
	out := map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": acc["created"],
		"model":   qoderStrAny(acc["model"]),
		"choices": []any{map[string]any{
			"index":         0,
			"message":       message,
			"finish_reason": acc["finish_reason"],
		}},
	}
	if u, ok := acc["usage"].(map[string]any); ok {
		out["usage"] = u
	}
	b, err := json.Marshal(out)
	if err != nil {
		return raw
	}
	return string(b)
}

// sanitizeID 只保留 [A-Za-z0-9_-]
func sanitizeID(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-'
		if ok {
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

// pipeQoderStream Qoder SSE → 客户端协议（按原始块读取）
//
// 上游把 OpenAI chunk 包在 {"statusCodeValue":200,"body":"..."} 里，
// body 是字符串，所以必须按 \n\n 找帧边界并做两层解包。
func pipeQoderStream(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, isResponses, isAnthropic bool, modelHint string, out StreamOutcome, guard *StreamGuard) StreamOutcome {
	conv := NewQoderStreamConverter()
	// 统一 sink：过透支 guard、采指标并转成客户端协议（见 private_stream_guard.go）。
	sink := newPrivateStreamSink(w, flusher, isResponses, isAnthropic, modelHint, &out, guard)
	buf := make([]byte, 32*1024)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if s := conv.Feed(string(buf[:n])); s != "" {
				if sink.emit(s) {
					return out
				}
			}
			if conv.SSEError() != "" {
				break
			}
		}
		if err != nil {
			// 客户端断开导致的 context.Canceled 不算上游失败
			if err != io.EOF && !errors.Is(err, context.Canceled) {
				out.Err = err
			}
			break
		}
	}
	if conv.SSEError() != "" {
		out.ErrMsg = conv.SSEError()
		return out
	}
	sink.close()
	// Qoder 的 usage 可能出现在任何 chunk 里；未采到时不覆盖已观测值
	if conv.Usage() != nil {
		u := ExtractUsageTokens(conv.Usage())
		sink.applyUsage(&u, "")
	} else {
		sink.applyUsage(nil, "")
	}
	return out
}
