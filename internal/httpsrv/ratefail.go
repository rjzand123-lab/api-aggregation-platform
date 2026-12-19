// 上游限流的对外表达：429 + Retry-After，并给账号记冷却（与 queuefail.go 同思路）。
package httpsrv

import "aiapigo/internal/app"

// rateLimitRetryAfter 本次失败是否上游限流；是则返回应退避的秒数（0=不是）。
func rateLimitRetryAfter(at *app.AttemptResult, reason, norm string) int {
	if norm == app.CodeUpstreamRateLimit {
		return app.UpstreamRateLimitCooldownSeconds
	}
	if app.UpstreamRateLimitSignal([]byte(reason), []byte(quotaFailureText(at))) {
		return app.UpstreamRateLimitCooldownSeconds
	}
	return 0
}

// markRateLimitCooldownFromFailure 按失败文本给该账号补记限流冷却（只给确定失败路径调用）
func (s *Server) markRateLimitCooldownFromFailure(res *app.FailoverResult, text string) {
	if s == nil || res == nil || res.SourceKey == nil || text == "" {
		return
	}
	s.App.RateLimitCooldownFromFailure(res.Source, res.SourceKey, text)
}
