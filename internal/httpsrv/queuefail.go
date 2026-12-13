// 上游「排队中」的对外表达：改判 429 + Retry-After，并让账号按秒数冷却。
//
// 沿用外层码会有两个后果：403 被客户端当成鉴权失败（不重试），
// 502 被客户端立刻重试（把正在排队的上游再打一遍）。
// 判据在 app.UpstreamQueueSignal，这里只负责对外表达。
package httpsrv

import (
	"aiapigo/internal/app"
)

// queueRetryAfter 本次失败是否为「上游排队」；是则返回应退避的秒数
//
// 返回 0 表示不是排队，调用方保持原有逻辑不变。reason 传流内错误文案
// （流式路径此时 at.Body 还没读，只有这段文本有货）。
func queueRetryAfter(at *app.AttemptResult, reason string) int {
	sig := app.UpstreamQueueSignal(bodyOf(at), []byte(reason))
	if !sig.Queued {
		return 0
	}
	return app.QueueRetrySeconds(sig)
}

// bodyOf 取失败结果的上游正文（at 为空时返回 nil）
func bodyOf(at *app.AttemptResult) []byte {
	if at == nil {
		return nil
	}
	return at.Body
}

// markQueueCooldownFromFailure 按失败文本补记排队冷却（只给确定失败的路径调用）
func (s *Server) markQueueCooldownFromFailure(res *app.FailoverResult, text string) {
	if s == nil || res == nil || res.SourceKey == nil || text == "" {
		return
	}
	s.App.QueueCooldownFromFailure(res.Source, res.SourceKey, text)
}
