// 流式管道收尾：上游读完（或提前掐断）之后，把各协议自己的结束事件补齐。
//
// 从 response_part2.go 拆出（2026-12-03）：接入透支掐断后主流程涨到 223 行，
// 逼近 240 死线。「逐帧转发」与「收尾补帧」本来就是两件事，拆开后
// 主流程回到 200 行以内，改收尾顺序也不必再翻整条管道。
package app

// finishStream 流式收尾：顺序不能变（trae Finish → 出向转换器 Finish → chat 兜底末帧）。
//
// 透支掐断时 sw.Stop() 为 true：write 已是空操作，收尾序列早已在 abortOverdraft
// 里发过，这里再补会重复 [DONE] / message_stop，让部分客户端渲染两次。
func finishStream(sw *streamWriter, toClient clientStreamConv, anthConv *AnthropicStreamConverter, respConv *ResponsesStreamConverter, traeConv *TraeStreamConverter, frSeen bool) {
	out := sw.out
	write := sw.write
	// 估算只产出展示用量（与真实 usage 分开存，计费只看 out.Usage）。
	applyEstimate := func(u *Usage) *Usage {
		if u == nil {
			return nil
		}
		real := *u
		if real.Cached == 0 && out.cacheHint > 0 && real.Prompt > 0 {
			hit := out.cacheHint
			if hit > real.Prompt {
				hit = real.Prompt
			}
			real.Cached = hit
			out.CacheSource = sessionCacheSourceEstimate
		}
		return &real
	}
	if traeConv != nil {
		traeConv.SetEstimate(applyEstimate)
		if toClient != nil {
			write(toClient.Feed(traeConv.Finish()))
		} else {
			write(traeConv.Finish())
		}
		if u := traeConv.Usage(); u != nil {
			out.Usage = *u
		}
		if u := traeConv.DisplayUsage(); u != nil {
			out.DisplayUsage = *u
		}
		out.ErrMsg = traeConv.SSEError()
	}

	if toClient != nil {
		if anthConv != nil {
			anthConv.SetEstimate(applyEstimate)
		}
		if respConv != nil {
			respConv.SetEstimate(applyEstimate)
		}
		write(toClient.Finish())
		if respConv != nil {
			if u := respConv.Usage(); u != nil {
				out.DisplayUsage = *applyEstimate(u)
			}
		}
		if anthConv != nil {
			if u := anthConv.Usage(); u != nil {
				out.Usage = *u
			}
			if u := anthConv.DisplayUsage(); u != nil {
				out.DisplayUsage = *u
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
		display := applyEstimate(&out.Usage)
		if display != nil {
			write(ChatFinalChunk(sw.meta, display))
		}
	}
}
