// Trae agent-v3 SSE 增量解析与流式/整段翻译包装。
package app

import (
	"bytes"
	"io"
	"strings"
)

// ---- SSE 解析与流式包装 ----

// traeA3Parser 增量 SSE 帧解析（按字节缓冲，UTF-8 跨 chunk 安全）
//
// 与通用 EventSource 的差异：无 event: 行时允许裸 JSON 行（部分网关直接
// 逐行吐 JSON）；一帧可有多行 data:。
type traeA3Parser struct {
	pending []byte
	buf     []byte
	event   string
	datas   []string
	sawKV   bool
	sink    func(name, data string)
}

// feed 喂入一段字节并派发完整帧
func (p *traeA3Parser) feed(chunk []byte) {
	p.buf = append(p.buf, chunk...)
	for {
		idx := bytes.IndexByte(p.buf, '\n')
		if idx < 0 {
			break
		}
		line := string(p.buf[:idx])
		p.buf = p.buf[idx+1:]
		line = strings.TrimSuffix(line, "\r")
		p.acceptLine(line)
	}
}

// acceptLine 处理一行 SSE
func (p *traeA3Parser) acceptLine(line string) {
	if line == "" {
		p.flushFrame()
		return
	}
	if strings.HasPrefix(line, ":") {
		return
	}
	field, value, hasColon := strings.Cut(line, ":")
	if hasColon {
		value = strings.TrimPrefix(value, " ")
	}
	switch field {
	case "event":
		p.event, p.sawKV = value, true
	case "data":
		p.datas = append(p.datas, value)
		p.sawKV = true
	case "id", "retry":
	default:
		// 裸 JSON 行（无 event:/data: 前缀的网关）
		if !p.sawKV && strings.HasPrefix(strings.TrimSpace(line), "{") {
			p.datas = append(p.datas, strings.TrimSpace(line))
		}
	}
}

// flushFrame 派发当前帧
func (p *traeA3Parser) flushFrame() {
	if len(p.datas) == 0 {
		p.event = ""
		return
	}
	name := p.event
	data := strings.Join(p.datas, "\n")
	p.event, p.datas = "", nil
	p.sink(name, data)
}

// closeParser 收尾剩余缓冲并派发最后一帧
func (p *traeA3Parser) closeParser() {
	if len(p.buf) > 0 {
		line := strings.TrimSuffix(string(p.buf), "\r")
		p.buf = nil
		p.acceptLine(line)
	}
	p.flushFrame()
}

// traeA3StreamReader 把 agent-v3 响应流实时翻译为旧 Trae SSE
type traeA3StreamReader struct {
	rc      io.ReadCloser
	state   *traeA3TranslateState
	parser  *traeA3Parser
	buf     []byte // 待输出
	srcDone bool
	srcErr  error
	closed  bool
}

// newTraeA3StreamReader 包装流式响应
func newTraeA3StreamReader(rc io.ReadCloser, allowed map[string]bool) *traeA3StreamReader {
	st := newTraeA3TranslateState(allowed)
	r := &traeA3StreamReader{rc: rc, state: st}
	r.parser = &traeA3Parser{sink: st.handleEvent}
	return r
}

// drain 把状态机缓冲搬进待输出缓冲
func (r *traeA3StreamReader) drain() {
	if r.state.out.Len() == 0 {
		return
	}
	r.buf = append(r.buf, r.state.out.String()...)
	r.state.out.Reset()
}

// finishOnce 收尾解析并 finalize（幂等）
func (r *traeA3StreamReader) finishOnce() {
	if r.state.finalized || r.state.errorSeen {
		return
	}
	r.parser.closeParser()
	r.state.finalize()
}

// Read 读翻译后的字节
func (r *traeA3StreamReader) Read(p []byte) (int, error) {
	for len(r.buf) == 0 {
		if r.closed {
			return 0, io.EOF
		}
		if r.srcDone {
			if r.srcErr != nil {
				err := r.srcErr
				r.srcErr = nil
				return 0, err
			}
			return 0, io.EOF
		}
		chunk := make([]byte, 8192)
		n, err := r.rc.Read(chunk)
		if n > 0 {
			r.parser.feed(chunk[:n])
			if r.state.sawTerminal || r.state.errorSeen {
				r.finishOnce()
				r.srcDone = true
				r.drain()
				break
			}
			r.drain()
		}
		if err != nil {
			r.finishOnce()
			r.drain()
			r.srcDone = true
			if err != io.EOF {
				r.srcErr = err
			} else if len(r.buf) == 0 {
				return 0, io.EOF
			}
		}
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}

// Close 关闭底层响应流
func (r *traeA3StreamReader) Close() error {
	r.closed = true
	return r.rc.Close()
}

// traeA3TranslateAll 非流式：把整段 agent-v3 SSE 翻译成旧 Trae SSE 文本
func traeA3TranslateAll(raw string, allowed map[string]bool) string {
	st := newTraeA3TranslateState(allowed)
	parser := &traeA3Parser{sink: st.handleEvent}
	parser.feed([]byte(raw))
	parser.closeParser()
	st.finalize()
	return st.out.String()
}
