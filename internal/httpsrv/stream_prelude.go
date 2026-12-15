// 等待上游响应头期间的保活包装：长 prompt 流式请求不再在 20~30 秒被客户端判无响应断开。
// 网关要等上游真正出内容才发响应头（空流才能回真实 502），而长 prompt 上游
// 可能 30 秒以上才回数据。这里在转发前包一层 ResponseWriter：8 秒还没内容就
// 先发 SSE 响应头和 `: keepalive` 注释帧，之后每 5 秒一帧，有内容即停；
// 代价是保活后状态码锁定 200，失败只能走流内错误帧（见 writePreludeStreamError）。
package httpsrv

import (
	"io"
	"net/http"
	"sync"
	"time"

	"aiapigo/internal/app"
)

// 保活节奏：8 秒先发一帧，之后每 5 秒一帧。
// 8 秒留出「8 秒内就失败仍可回真实错误码」的窗口，又远小于客户端约 28 秒的空闲超时。
var (
	streamPreludeFirst = 8 * time.Second
	streamPreludeEvery = 5 * time.Second
)

// streamPrelude 等待期保活包装器
type streamPrelude struct {
	http.ResponseWriter
	flusher http.Flusher
	stop    chan struct{}
	once    sync.Once
	wg      sync.WaitGroup

	mu             sync.Mutex
	fired          bool // 是否已发过保活（响应头与 200 已上线）
	headerSent     bool // 调用方是否已自行发过响应头（内容马上要写，不必再补保活）
	contentStarted bool // 是否已开始写真正的内容
}

// newStreamPrelude 创建包装器并启动保活计时
func newStreamPrelude(w http.ResponseWriter, flusher http.Flusher) *streamPrelude {
	p := &streamPrelude{ResponseWriter: w, flusher: flusher, stop: make(chan struct{})}
	// 头在主 goroutine 一次性设好，保活 goroutine 不再碰 Header 映射（避免并发写）。
	// 若保活未触发而改走 JSON 错误体，writeJSON 会把 Content-Type 改回 JSON。
	for _, kv := range app.StreamRespHeaders() {
		w.Header().Set(kv[0], kv[1])
	}
	p.wg.Add(1)
	go p.loop()
	return p
}

// loop 定时发保活，收到停止信号或内容开始后退出
func (p *streamPrelude) loop() {
	defer p.wg.Done()
	timer := time.NewTimer(streamPreludeFirst)
	defer timer.Stop()
	for {
		select {
		case <-p.stop:
			return
		case <-timer.C:
			if !p.send() {
				return
			}
			timer.Reset(streamPreludeEvery)
		}
	}
}

// send 发一帧保活；返回 false 表示内容已开始，不必再等
func (p *streamPrelude) send() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.contentStarted || p.headerSent {
		return false
	}
	if !p.fired {
		p.ResponseWriter.WriteHeader(http.StatusOK)
		p.fired = true
	}
	// 注释帧：SSE 标准允许，OpenAI/Anthropic/Responses 的解析器都跳过注释行。
	_, _ = io.WriteString(p.ResponseWriter, ": keepalive\n\n")
	p.flusher.Flush()
	return true
}

// Header 透传底层响应头（保活发头之前调用方设的头仍然生效）
func (p *streamPrelude) Header() http.Header { return p.ResponseWriter.Header() }

// WriteHeader 保活已发头后忽略重复的 WriteHeader（状态码已锁成 200）
func (p *streamPrelude) WriteHeader(code int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fired {
		return
	}
	p.headerSent = true
	p.ResponseWriter.WriteHeader(code)
}

// Write 写真正的内容：先停保活，再原样写到底层
func (p *streamPrelude) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.contentStarted {
		p.contentStarted = true
		p.once.Do(func() { close(p.stop) })
	}
	// 持锁写：保活 goroutine 可能正持锁发注释帧，两者不能并发写 ResponseWriter。
	return p.ResponseWriter.Write(b)
}

// Flush 持锁透传到底层，避免与保活 goroutine 并发刷同一个 ResponseWriter
func (p *streamPrelude) Flush() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.flusher.Flush()
}

// Fired 是否已发过保活（失败收尾据此决定写流内错误帧还是 JSON）
func (p *streamPrelude) Fired() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.fired
}

// Close 停止保活并等待 goroutine 退出（handler 返回前 defer 调用）
func (p *streamPrelude) Close() {
	p.once.Do(func() { close(p.stop) })
	p.wg.Wait()
}

// preludeFired 报告等待期保活是否已经替客户端开了流
func preludeFired(w http.ResponseWriter) bool {
	if p, ok := w.(*streamPrelude); ok {
		return p.Fired()
	}
	return false
}

// writePreludeStreamError 保活已开流时把失败写成协议合法的流内错误帧
//
// 返回 true 表示已经写过错误帧，调用方不要再写 JSON 状态码；返回 false
// 表示保活没触发，调用方仍可按真实状态码写 JSON 错误体。
func writePreludeStreamError(w http.ResponseWriter, isResponses, isAnthropic bool, msg, typ string, code int) bool {
	if !preludeFired(w) {
		return false
	}
	if f, ok := w.(http.Flusher); ok {
		writeStreamError(w, f, isResponses, isAnthropic, msg, typ, code)
	}
	return true
}
