// 私有协议流式转换器的缓冲上限（豆包 / Qoder 共用），与通用 SSE 的 4MB 对齐：
// 超限即终止请求并经 SSEError 上报，防止无帧边界字节流导致内存无界增长。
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
