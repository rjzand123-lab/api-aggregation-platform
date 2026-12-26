// 阶段 8：request_logs 指标字段取值辅助（入站协议 / 上游模型 / 重试次数 / 上游状态）。
package httpsrv

import "aiapigo/internal/app"

// inboundProtocolName 入站协议名（落 request_logs.protocol）：openai / anthropic / responses
func inboundProtocolName(in v1Inbound) string {
	if in.anthropic {
		return "anthropic"
	}
	if in.isResponses {
		return "responses"
	}
	return "openai"
}

// logProtocol 从质量元信息取入站协议名；未显式设置时按 protocol_in 诊断值兜底
func logProtocol(q qualityMeta) string {
	if q.Protocol != "" {
		return q.Protocol
	}
	switch strOf(q.Quality, "protocol_in") {
	case "responses":
		return "responses"
	case "anthropic":
		return "anthropic"
	case "chat":
		return "openai"
	}
	return ""
}

// logUpstreamModel 取实际上游模型名：优先成功尝试的身份解析，再退回诊断袋快照
func logUpstreamModel(res *app.FailoverResult, at *app.AttemptResult, q qualityMeta) string {
	if res != nil {
		if m := app.UpstreamModelName(res.AttemptIdentity); m != "" {
			return m
		}
	}
	if at != nil {
		if m := app.UpstreamModelName(at.Identity); m != "" {
			return m
		}
	}
	return strOf(q.Quality, "upstream_model")
}

// logRetryCount 上游重试次数 = 尝试数 - 1（未采集到尝试数记 0）
func logRetryCount(q qualityMeta) int {
	n := intOfAny(q.Quality, "attempt_count")
	if n <= 1 {
		return 0
	}
	return n - 1
}

// upstreamStatusOf 上游真实 HTTP 状态码；没有尝试结果记 0
func upstreamStatusOf(at *app.AttemptResult) int {
	if at == nil {
		return 0
	}
	return at.HTTP
}
