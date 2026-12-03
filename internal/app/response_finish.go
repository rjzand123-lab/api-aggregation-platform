// 流式管道收尾：上游读完（或提前掐断）之后，把各协议自己的结束事件补齐。
//
// 从 response_part2.go 拆出（2026-12-03）：接入透支掐断后主流程涨到 223 行，
// 逼近 240 死线。「逐帧转发」与「收尾补帧」本来就是两件事，拆开后
// 主流程回到 200 行以内，改收尾顺序也不必再翻整条管道。
package app

// finishStream 流式收尾
//
// 顺序不能变，三段各有前置依赖：
//  1. 私有协议转换器（trae）的 Finish()：它可能吐出最后一帧正文，
//     必须在出向转换器 Finish() 之前喂进去，否则末帧丢失。
//  2. 出向转换器（responses / anthropic）的 Finish()：补发协议结束事件。
//  3. chat 客户端兜底末帧：仅在**上游没给过 finish_reason** 时补
//     （frSeen），否则会重复一个 finish_reason 帧，严格客户端会报错。
//
// 透支掐断时 sw.Stop() 为 true：write 已是空操作，这里的所有补帧都会
// 被静默丢弃——收尾序列早已在 abortOverdraft 里发过了，不能再发第二份
// （重复的 [DONE] / message_stop 会让部分客户端把同一条消息渲染两次）。
func finishStream(sw *streamWriter, toClient clientStreamConv, anthConv *AnthropicStreamConverter, traeConv *TraeStreamConverter, frSeen bool) {
	out := sw.out
	write := sw.write
	if traeConv != nil {
		if toClient != nil {
			write(toClient.Feed(traeConv.Finish()))
		} else {
			write(traeConv.Finish())
		}
		if u := traeConv.Usage(); u != nil {
			out.Usage = *u
		}
		out.ErrMsg = traeConv.SSEError()
	}

	if toClient != nil {
		write(toClient.Finish())
		if anthConv != nil {
			if u := anthConv.Usage(); u != nil {
				out.Usage = *u
			}
			// 透支掐断时 FinishRsn 已经是 overdraft，不让转换器的正常结束原因
			// 覆盖它——日志要能区分「正常 end_turn」与「被余额掐断」。
			if r := anthConv.FinishReason(); r != "" && !sw.Stop() {
				out.FinishRsn = r
			}
		}
		return
	}
	if !frSeen {
		// 上游直接断流（没有 [DONE]）时也给 chat 客户端补末帧
		write(ChatFinalChunk(sw.meta, &out.Usage))
	}
}
