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
	// usage 流里出现过的最后一次用量（Qoder 带的是累计值，取最新即可）
	//
	// 为什么必须在这里收集：转换器是流式管道里唯一逐帧看到上游 chunk 的地方。
	// 此前它只把 chunk 转给客户端、从不留存用量，pipeQoderStream 也就
	// 无从得知这次调用烧了多少 token → request_logs 里 token 全 0。
	usage map[string]any
}

// NewQoderStreamConverter 构造转换器
func NewQoderStreamConverter() *QoderStreamConverter {
	return &QoderStreamConverter{}
}

// Feed 喂一块数据，返回要发给客户端的 SSE 文本
//
// 业务错误写到 streamErr，调用方按失败上报。
func (c *QoderStreamConverter) Feed(chunk string) string {
	// 缓冲上限：上游持续吐不含空行（帧边界）的字节流时不得无界累积（见 stream_limits.go）。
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
		data := QoderFrameData(c.buf[:pos])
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

// Usage 本次流里观察到的用量（可能为 nil：上游没给）
func (c *QoderStreamConverter) Usage() map[string]any { return c.usage }
