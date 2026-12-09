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

// streamWriter 流式响应写入口
//
// 为什么做成结构体而不是在 pipeStream 里闭包：写入口需要携带的可变状态
// （是否已掐断）要能被循环条件读到，闭包只能通过外层变量共享，
// 而外层变量一旦被多个分支使用就很容易漏判（这正是改造前 write 与
// writeSSELine 两套写法的由来）。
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

// ensureStreamHeaders 首次真正写字节时把响应头（含 200）发出去
//
// 为什么必须推迟到这一刻：Header 在 WriteHeader 之后改不了，状态码也是
// 在那一刻定下来的。改造前在 pipeStream 入口就 WriteHeader(200)+Flush，
// 于是**上游一个字节都没吐**时客户端手里已经有 200，错误只能写进流内，
// 客户端拿到「200 + 空流 + [DONE]」——就是审查报告里的「伪成功」。
// 推迟之后，空流/首帧前失败还能用真实 HTTP 错误码收尾
// （见 internal/httpsrv/streamfail_write.go）。
//
// 不在这里 Flush：让响应头与首帧在同一次 flush 里出去。改造前那次
// Flush 发的是空 body，纯粹多一个空包；对客户端而言首帧内容与顺序不变。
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

// write 写一段文本给客户端；已掐断时静默丢弃
//
// !ContentSeen 时连收尾补帧也不写：上游一个内容帧都没有（空流 / 只有
// [DONE] / 只有心跳注释）时，一个字节都不发，响应头也随之不发，
// 调用方（httpsrv）才能用真实状态码收尾。只要有内容，本函数写出的字节
// 与改造前逐字节相同——改的只是「第一个字节何时发、连带响应头」。
func (sw *streamWriter) write(s string) {
	if s == "" || sw.stopped || !sw.out.ContentSeen {
		return
	}
	ensureStreamHeaders(sw.w, sw.out)
	_, _ = io.WriteString(sw.w, s)
	sw.flusher.Flush()
	sw.out.WroteAny = true
}

// feedUpstream 用**上游 chat 帧**喂透支限制器；返回 true 表示已超限并完成收尾
//
// 为什么计数点在这里、而不是在 write 里：write 拿到的是**出向帧**，
// responses / anthropic 客户端的那份已经不是 chat 形状，StreamDelta
// 解析不出正文，于是这两条协议永远不会超限——等于给它们留了无限透支的口子。
// 上游 chat 帧是三条路径共同的、语义唯一的输入（trae 私有帧经转换后
// 同样落成 chat 帧），在这里计数才能保证「不论客户端用哪套协议，限额一致」。
//
// 只统计正文与思维链增量：SSE 信封每帧百来字节，按信封算会把限额
// 算小一个数量级（详见 StreamGuard.Feed）。
func (sw *streamWriter) feedUpstream(chunk string) bool {
	if sw.stopped || sw.guard == nil {
		return false
	}
	if !sw.guard.Feed(chunk) {
		return false
	}
	sw.abortOverdraft()
	return true
}

// abortOverdraft 透支超限时的收尾
//
// 收尾序列（说明 + finish_reason + [DONE]/转换器 Finish）由
// overdraftAbort 生成，与复读熔断共用一份实现，见 repetition_abort.go。
//
// 关键：收尾文本**不经过 guard**，否则它自己的说明帧会被算进下一次判定，
// 在极小限额下可能连收尾都写不完。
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

// Stop 立刻停止转发（调用方在循环里判它决定何时不再读上游）
func (sw *streamWriter) Stop() bool { return sw.stopped }
