// Qoder SSE 解析 → OpenAI chat 形状（protocol=qoder 专用）。
//
// Qoder 的 `data:` 是双层信封：
//
//	data:{"statusCodeValue":200,"body":"{\"choices\":[...]}"}
//
// body 是**字符串**，里面才是 OpenAI chunk；流末内层 body 为 "[DONE]"，
// 另有 event:finish 事件（忽略）。
//
// 本文件：解信封（错误/配额/控制哨兵）、流式转换器、非流式聚合。
// 对齐 PHP common/qoder-stream.php。
package app

import (
	"encoding/json"
	"strconv"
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
				Message: "Qoder 上游 " + itoaQoder(code) + "：" + truncateString(detail, 300),
			}
		}
		if inner, ok := body.(map[string]any); ok {
			return QoderEvent{Kind: "chunk", Chunk: inner}
		}
		inner := strings.TrimSpace(strAny(body))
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

// strAny 把任意值转字符串（PHP 的 (string) 语义）
func strAny(v any) string {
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

func itoaQoder(n int) string { return strconv.Itoa(n) }

// QoderFrameData 取一个 SSE 帧里的 data 内容（多行 data 用换行拼接）
func QoderFrameData(frame string) string {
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
}

// NewQoderStreamConverter 构造转换器
func NewQoderStreamConverter() *QoderStreamConverter {
	return &QoderStreamConverter{}
}

// Feed 喂一块数据，返回要发给客户端的 SSE 文本
//
// 业务错误写到 streamErr，调用方按失败上报。
func (c *QoderStreamConverter) Feed(chunk string) string {
	c.buf += chunk
	out := strings.Builder{}
	for {
		pos := strings.Index(c.buf, "\n\n")
		if pos < 0 {
			break
		}
		data := QoderFrameData(c.buf[:pos])
		c.buf = c.buf[pos+2:]
		if data == "" {
			continue
		}
		ev := QoderUnwrapEvent(data)
		switch ev.Kind {
		case "chunk":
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

// qoderMergeChunk 合并一个 chunk 到聚合器（非流式用）：正文/思考链/tool_calls/用量
func qoderMergeChunk(chunk map[string]any, acc map[string]any) {
	if v, ok := chunk["id"]; ok && v != nil {
		acc["id"] = strAny(v)
	}
	if v, ok := chunk["model"]; ok && v != nil {
		acc["model"] = strAny(v)
	}
	if v, ok := chunk["created"]; ok && v != nil {
		acc["created"] = firstInt(chunk, "created")
	}
	if u, ok := chunk["usage"].(map[string]any); ok {
		acc["usage"] = u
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
			acc[k] = strAny(acc[k]) + v
		}
	}
	if tcs, ok := delta["tool_calls"].([]any); ok {
		calls, _ := acc["tool_calls"].([]any)
		for i, raw := range tcs {
			tc, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			idx := i
			if v, ok := tc["index"]; ok {
				idx = intFromAny(v)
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
				slot["id"] = strAny(slot["id"]) + strAny(v)
			}
			if f, ok := tc["function"].(map[string]any); ok {
				if v, ok := f["name"]; ok {
					fn["name"] = strAny(fn["name"]) + strAny(v)
				}
				if v, ok := f["arguments"]; ok {
					fn["arguments"] = strAny(fn["arguments"]) + strAny(v)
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
		ev := QoderUnwrapEvent(QoderFrameData(frame))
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
		// 上游把业务错误藏在 HTTP 200 的信封里；非流式也必须让客户端看见，不能伪装成空回复
		b, _ := json.Marshal(map[string]any{
			"error": map[string]any{
				"message": errMsg, "type": "upstream_error", "code": "qoder_upstream",
			},
		})
		return string(b)
	}
	message := map[string]any{"role": "assistant", "content": strAny(acc["content"])}
	if rc := strAny(acc["reasoning_content"]); rc != "" {
		message["reasoning_content"] = rc
	}
	if calls, ok := acc["tool_calls"].([]any); ok && len(calls) > 0 {
		message["tool_calls"] = calls
	}
	id := "chatcmpl-" + sanitizeID(strAny(acc["id"]))
	if strAny(acc["id"]) == "" {
		id = "chatcmpl-" + randomHex(16)
	}
	out := map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": acc["created"],
		"model":   strAny(acc["model"]),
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

// intFromAny 宽松取 int
func intFromAny(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int64:
		return int(x)
	case int:
		return x
	case string:
		return atoiSafe(x)
	}
	return 0
}
