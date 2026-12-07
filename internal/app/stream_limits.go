// 私有协议流式转换器的缓冲上限（豆包 / Qoder 共用）。
//
// 背景（2026-12-07 全仓审查）：私有协议管道在读循环入口就接管字节流，缓冲
// 是裸字符串拼接：上游持续输出不含帧边界（空行）的字节流时，尾巴会一直
// 累积、永不设上限 → 单请求内存无界增长，几个并发就能把网关 OOM 重启。
// 通用 SSE 路径有 4MB 上限（response_part2.go 的 scanner），这里与之对齐：
// 超限即终止该请求并通过 SSEError 上报（走现有失败/中断路径，不 panic），
// 同时记一条可排查的日志。
//
// 注：doubao_pipe.go / response_part4.go 里 32KB 的 buf 只是单次 read 的
// 中转缓冲（固定大小），真正的无界累积发生在下面两个转换器的 Feed。
package app

import "log"

// streamMaxBufBytes 缓冲硬上限（4MB），与通用 SSE 路径对齐。
const streamMaxBufBytes = 4 << 20

// doubaoBufOverflow 若追加 chunk 会超出上限，则清空缓冲、置错误并返回 true。
func (c *DoubaoStreamConverter) doubaoBufOverflow(chunk string) bool {
	if len(c.buf)+len(chunk) <= streamMaxBufBytes {
		return false
	}
	cur := len(c.buf)
	c.errMsg = "上游流缓冲超过 4MB 仍无完整帧，已终止该请求"
	c.buf = ""
	log.Printf("doubao: 流缓冲超限（已有 %d 字节 + 新到 %d 字节 > %d），终止请求", cur, len(chunk), streamMaxBufBytes)
	return true
}

// qoderBufOverflow 同上（Qoder 转换器）。
func (c *QoderStreamConverter) qoderBufOverflow(chunk string) bool {
	if len(c.buf)+len(chunk) <= streamMaxBufBytes {
		return false
	}
	cur := len(c.buf)
	c.streamErr = "上游流缓冲超过 4MB 仍无完整帧，已终止该请求"
	c.buf = ""
	log.Printf("qoder: 流缓冲超限（已有 %d 字节 + 新到 %d 字节 > %d），终止请求", cur, len(chunk), streamMaxBufBytes)
	return true
}

// geminiBufOverflow 同上（Gemini Code Assist 转换器）。
//
// Gemini 按单行换行符切分：未成型的行留在 c.buf，已收集的 data: 行留在
// dataLines（累计字节数记在 c.pend）。上游只要持续输出 newline 结尾但
// 从不输出空行（事件边界），dataLines 就会无界增长——故两处都要设上限。
func (c *GeminiStreamConverter) geminiBufOverflow(chunk string) bool {
	if len(c.buf)+len(chunk) <= streamMaxBufBytes && c.pend <= streamMaxBufBytes {
		return false
	}
	bufLen, pendLen := len(c.buf), c.pend
	c.streamErr = "上游流缓冲超过 4MB 仍无完整帧，已终止该请求"
	c.buf = ""
	c.dataLines = c.dataLines[:0]
	c.pend = 0
	log.Printf("geminicli: 流缓冲超限（buf=%d 新到=%d 累积 data=%d > %d），终止请求", bufLen, len(chunk), pendLen, streamMaxBufBytes)
	return true
}
