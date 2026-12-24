// 私有流统一出口：qoder/gemini-cli/doubao/anthropic 上游转出的 chat SSE
// 一律经此过透支 guard、采指标并转成客户端协议（修复 A5）。
package app

import (
	"net/http"
	"strings"
)

// privateStreamSink 私有流管道与统一写入口之间的桥
type privateStreamSink struct {
	sw       *streamWriter
	toClient clientStreamConv
	anth     *AnthropicStreamConverter
	out      *StreamOutcome
	meta     streamMeta
}

// newPrivateStreamSink 按客户端协议装配出向转换器与写入口（guard 为 nil 时行为同现状）
func newPrivateStreamSink(w http.ResponseWriter, flusher http.Flusher, isResponses, isAnthropic bool, modelHint string, out *StreamOutcome, guard *StreamGuard) *privateStreamSink {
	var toClient clientStreamConv
	var anth *AnthropicStreamConverter
	switch {
	case isAnthropic:
		anth = NewAnthropicStreamConverter(modelHint)
		toClient = anth
	case isResponses:
		toClient = NewResponsesStreamConverter()
	}
	p := &privateStreamSink{toClient: toClient, anth: anth, out: out}
	p.sw = newStreamWriter(w, flusher, toClient, &p.meta, out, guard)
	return p
}

// observe 从 chat SSE 文本里采 usage / finish_reason / tool_calls / Head
func (p *privateStreamSink) observe(sse string) {
	for _, line := range strings.Split(sse, "\n") {
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue
		}
		parseChatFrame(payload, p.out, &p.meta)
	}
}

// emit 输出来自上游转换器的一段 chat SSE；返回 true 表示已因透支掐断收尾、调用方须停
func (p *privateStreamSink) emit(sse string) bool {
	if sse == "" {
		return false
	}
	if sseHasContent(sse) {
		p.out.ContentSeen = true
	}
	p.observe(sse)
	if p.sw.feedUpstream(sse) {
		return true
	}
	p.writeFrames(sse)
	return false
}

// sseHasContent 这段 chat SSE 里是否有真正的数据帧（[DONE] 不算内容）
func sseHasContent(sse string) bool {
	for _, line := range strings.Split(sse, "\n") {
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload != "" && payload != "[DONE]" {
			return true
		}
	}
	return false
}

// finish 输出上游末帧（不置 ContentSeen，空流仍靠 sw.write 拦截），再补出向转换器收尾
func (p *privateStreamSink) finish(final string) {
	if final != "" {
		p.observe(final)
		if p.sw.feedUpstream(final) {
			return
		}
		p.writeFrames(final)
	}
	p.close()
}

// close 补出向转换器（responses / anthropic）的协议结束事件
func (p *privateStreamSink) close() {
	if p.toClient == nil {
		return
	}
	if s := p.toClient.Finish(); s != "" {
		p.sw.write(s)
	}
}

// writeFrames 逐行喂给出向转换器（保留空行，空行才是 SSE 帧边界）
func (p *privateStreamSink) writeFrames(sse string) {
	if p.toClient == nil {
		p.sw.write(sse)
		return
	}
	for _, line := range strings.Split(sse, "\n") {
		if s := p.toClient.Feed(line + "\n"); s != "" {
			p.sw.write(s)
		}
	}
}

// applyUsage 汇总上游与出向转换器采集的 usage / finish_reason（须在 close 之后调用）
//
// 出向 anthropic 转换器的用量取自转给它的 chat 帧；上游转换器自采的用量优先，
// 因为它是上游权威值。透支掐断时不让正常 finish_reason 覆盖 overdraft。
func (p *privateStreamSink) applyUsage(up *Usage, finish string) {
	if p.anth != nil {
		// 观测到的 chat usage 含 cached 明细，已有时不要被出向转换器的两字段口径覆盖
		if u := p.anth.Usage(); u != nil && p.out.Usage.Total == 0 {
			p.out.Usage = *u
		}
		if r := p.anth.FinishReason(); r != "" && !p.sw.Stop() {
			p.out.FinishRsn = r
		}
	}
	if p.sw.Stop() {
		return
	}
	if up != nil {
		p.out.Usage = *up
	}
	if p.out.FinishRsn == "" && finish != "" {
		p.out.FinishRsn = finish
	}
}
