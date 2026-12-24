// 豆包流式管道（从 response_part2.go 的 pipeStream 分派而来）。
// 豆包上游是「id:/event:/data:」三行帧，必须自己切帧；按行转发会把 event 行
// 当无 data 事件发出去，严格客户端（OpenAI SDK）遇到会整条流挂掉。
package app

import (
	"io"
	"net/http"
)

// pipeDoubaoStream 豆包帧流 → 客户端协议
func pipeDoubaoStream(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, isResponses, isAnthropic bool, modelHint string, out StreamOutcome, guard *StreamGuard) StreamOutcome {
	conv := NewDoubaoStreamConverter(modelHint)

	// 统一 sink：过透支 guard、采指标并转成客户端协议（见 private_stream_guard.go）。
	sink := newPrivateStreamSink(w, flusher, isResponses, isAnthropic, modelHint, &out, guard)

	buf := make([]byte, 32*1024)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if s := conv.Feed(string(buf[:n])); s != "" {
				// Feed 返非空 = 上游真的产出了内容帧（ContentSeen 由 sink.emit 置位）。
				if sink.emit(s) {
					return out
				}
			}
			// 业务错误帧（STREAM_ERROR）到达即停：继续读只会拿到空尾巴
			// 只认真正的错误帧：SSEError() 在「尚未收到结束标记」时也会报截断，
			// 那是读到 EOF 之后的结论，不能用来中断读取循环。
			if conv.errMsg != "" {
				break
			}
		}
		if err != nil {
			if err != io.EOF {
				out.Err = err
			}
			break
		}
	}

	// 上游错误帧优先上报：此时不补末帧，避免把「限流」包装成正常结束
	if msg := conv.SSEError(); msg != "" {
		out.ErrMsg = msg
		return out
	}

	// 上游整条流一个内容帧都没有时，收尾帧也不写：sw.write 按 ContentSeen
	// 拦截（豆包的 Finish() 无条件下发末帧+[DONE]，不拦就会发一个只含
	// 收尾帧的空流，客户端仍是 200 + 空内容）。
	sink.finish(conv.Finish())
	sink.applyUsage(conv.Usage(), "stop")
	return out
}
