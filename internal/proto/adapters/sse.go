// 通用标准 SSE 编解码：按行解析 data/event/注释，多行 data 拼接，单帧写出与 flush。
package adapters

import (
	"bytes"
	"io"
	"net/http"
	"strings"
)

// SSEEvent 一帧标准 SSE 事件（Data 为多行 data 拼接结果）
type SSEEvent struct {
	Event string
	Data  string
	Done  bool
}

// SSEDecoder 增量 SSE 解码器：喂入任意切分字节，输出完整事件帧
type SSEDecoder struct {
	buf    []byte
	event  string
	data   []string
	hasDat bool
}

// Feed 追加原始字节并取出所有完整帧
func (d *SSEDecoder) Feed(chunk []byte) []SSEEvent {
	d.buf = append(d.buf, chunk...)
	var out []SSEEvent
	for {
		i := bytes.IndexByte(d.buf, '\n')
		if i < 0 {
			return out
		}
		line := strings.TrimSuffix(string(d.buf[:i]), "\r")
		d.buf = d.buf[i+1:]
		if ev, ok := d.line(line); ok {
			out = append(out, ev)
		}
	}
}

// Flush 输入结束时把残留的未换行事件取出
func (d *SSEDecoder) Flush() []SSEEvent {
	var out []SSEEvent
	if len(d.buf) > 0 {
		line := strings.TrimSuffix(string(d.buf), "\r")
		d.buf = nil
		if ev, ok := d.line(line); ok {
			out = append(out, ev)
		}
	}
	if d.hasDat {
		out = append(out, d.finish())
	}
	return out
}

// line 处理单行：空行收帧，冒号开头为注释，data/event 字段收集
func (d *SSEDecoder) line(line string) (SSEEvent, bool) {
	if line == "" || strings.HasPrefix(line, ":") {
		if d.hasDat {
			return d.finish(), true
		}
		return SSEEvent{}, false
	}
	field, val, _ := strings.Cut(line, ":")
	val = strings.TrimPrefix(val, " ")
	switch field {
	case "data":
		d.data = append(d.data, val)
		d.hasDat = true
	case "event":
		d.event = val
	}
	return SSEEvent{}, false
}

// finish 组装当前帧并重置累积状态
func (d *SSEDecoder) finish() SSEEvent {
	ev := SSEEvent{Event: d.event, Data: strings.Join(d.data, "\n")}
	ev.Done = strings.TrimSpace(ev.Data) == "[DONE]"
	d.event, d.data, d.hasDat = "", nil, false
	return ev
}

// ParseSSE 一次性解析整段 SSE 文本（丢弃空帧与注释，保留 [DONE] 标记）
func ParseSSE(raw []byte) []SSEEvent {
	dec := &SSEDecoder{}
	return append(dec.Feed(raw), dec.Flush()...)
}

// WriteSSE 写出一帧 SSE；event 为空时省略 event 行，随后立即 flush（flusher 为 nil 忽略）
func WriteSSE(w io.Writer, flusher http.Flusher, event, data string) error {
	var b strings.Builder
	if event != "" {
		b.WriteString("event: " + event + "\n")
	}
	b.WriteString("data: " + data + "\n\n")
	if _, err := io.WriteString(w, b.String()); err != nil {
		return err
	}
	if flusher != nil {
		flusher.Flush()
	}
	return nil
}
