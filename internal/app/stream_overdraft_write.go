// 流式输出的唯一写入口：把「透支掐断」这件横切的事收在一处。
//
// 从 response_part2.go 拆出（2026-12-03）：那里接入限制器后涨到 236 行，
// 逼近 240 死线。管道主流程（逐帧转发）与「一帧怎么写出、超限怎么收尾」
// 本来就是两件事，拆开后主流程回到 200 行附近，改协议收尾也不必翻管道。
package app

import (
	"io"
	"net/http"
	"time"
)

// streamWriter 流式响应写入口：带可变状态（是否已掐断），故用结构体而非闭包。
type streamWriter struct {
	w        http.ResponseWriter
	flusher  http.Flusher
	toClient clientStreamConv
	meta     *streamMeta
	out      *StreamOutcome
	guard    *StreamGuard

	// stopped 是否已因透支超限而收尾：置位后所有写操作变成空操作。
	//
	// 不能靠 return 立刻停：多个调用点（traeConv.Finish / toClient.Finish /
	// 收尾补末帧）都在循环外写帧，直接 return 会漏掉收尾序列，
	// 客户端拿到半截流却没有结束事件——正是「直接断开」的那个坑。
	stopped bool
}

// newStreamWriter 创建写入口
//
// guard 为 nil 表示余额充足（绝大多数请求）：此时 write 只做原来的
// 「写 + flush + 标记已输出」，一次判空而已，开销可忽略。
func newStreamWriter(w http.ResponseWriter, flusher http.Flusher, toClient clientStreamConv, meta *streamMeta, out *StreamOutcome, guard *StreamGuard) *streamWriter {
	return &streamWriter{w: w, flusher: flusher, toClient: toClient, meta: meta, out: out, guard: guard}
}

// streamRespHeaders 流式响应的三个头
//
// 收敛到一处：改造前 pipeStream 与三条私有管道各自 Set 同一组头，
// 任何一处漏了 X-Accel-Buffering，nginx 都会把整条流缓冲成一次性响应
// （客户端看到「卡住很久然后刷出全文」）。现在只有这一个来源。
var streamRespHeaders = [][2]string{
	{"Content-Type", "text/event-stream"},
	{"Cache-Control", "no-cache"},
	{"X-Accel-Buffering", "no"},
}

// StreamRespHeaders 返回流式响应的固定响应头（供 httpsrv 等待期保活复用同一份来源）
func StreamRespHeaders() [][2]string { return streamRespHeaders }

// ensureStreamHeaders 首次真正写字节时发响应头（含 200）：推迟才能让空流
// 仍回真实错误码（见 internal/httpsrv/streamfail_write.go）；不在这里 Flush，
// 让响应头与首帧一起出去。
func ensureStreamHeaders(w http.ResponseWriter, out *StreamOutcome) {
	if out.HeadersSent {
		return
	}
	out.HeadersSent = true
	if out.FirstContentAt.IsZero() {
		out.FirstContentAt = time.Now()
	}
	for _, kv := range streamRespHeaders {
		w.Header().Set(kv[0], kv[1])
	}
	w.WriteHeader(http.StatusOK)
}

// write 写一段文本给客户端；已掐断时静默丢弃。!ContentSeen 时一个字节都不写
// （响应头也不发），让 httpsrv 能用真实状态码收尾。
func (sw *streamWriter) write(s string) {
	if s == "" || sw.stopped || !sw.out.ContentSeen {
		return
	}
	ensureStreamHeaders(sw.w, sw.out)
	_, _ = io.WriteString(sw.w, s)
	sw.flusher.Flush()
	sw.out.WroteAny = true
}

// feedUpstream 用上游 chat 帧喂透支限制器，返回 true 表示已超限并收尾。
// 出向帧在 responses / anthropic 下已不是 chat 形状，必须在这里计数；
// 且只统计正文与思维链增量（见 StreamGuard.Feed）。
func (sw *streamWriter) feedUpstream(chunk string) bool {
	if sw.stopped || sw.guard == nil {
		return false
	}
	if !sw.guard.Feed(chunk) {
		return false
	}
	if sw.guard.ThinkFired() {
		sw.abortThinkQuota()
		return true
	}
	sw.abortOverdraft()
	return true
}

// abortOverdraft 透支超限收尾：序列由 overdraftAbort 生成（与复读熔断共用），
// 收尾文本不经过 guard，否则极小限额下连收尾都写不完。
func (sw *streamWriter) abortOverdraft() {
	sw.stopped = true
	sw.out.FinishRsn = overdraftFinishReason
	// 收尾序列绕开 write 的 ContentSeen 闸门（见 write 的注释）：
	// 它自己要写给客户端看，哪怕上游连一帧正文都没给过（首帧即超限）。
	// 头必须在这里补发，否则 io.WriteString 会触发 net/http 的隐式
	// WriteHeader(200)——少了 Content-Type，客户端不当 SSE 解析。
	ensureStreamHeaders(sw.w, sw.out)
	_, _ = io.WriteString(sw.w, overdraftAbort(sw.toClient, sw.meta, &sw.out.Usage))
	sw.flusher.Flush()
	// WroteAny 必须置位：收尾序列本身也是写出去的内容。
	//
	// 首帧就超限时（上游一口气吐了一大段），不置位会让调用方按
	// 「一个字节都没输出」记账——response_state 会判成空响应，
	// 用户拿到的却是半截回答 + 提示，两边对不上，扣费也会被跳过。
	sw.out.WroteAny = true
}

// abortThinkQuota 思考额度到顶收尾：与透支/复读共用同一套中止序列。
func (sw *streamWriter) abortThinkQuota() {
	sw.stopped = true
	sw.out.FinishRsn = thinkQuotaFinishReason
	sw.out.ContentSeen = true
	ensureStreamHeaders(sw.w, sw.out)
	_, _ = io.WriteString(sw.w, abortWithNote(sw.toClient, sw.meta, &sw.out.Usage, ThinkQuotaClientNote(sw.guard.thinkLimit)))
	sw.flusher.Flush()
	sw.out.WroteAny = true
}

// Stop 立刻停止转发（调用方在循环里判它决定何时不再读上游）
func (sw *streamWriter) Stop() bool { return sw.stopped }
