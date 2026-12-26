// 阶段 8 T8.9：错误原因归一化（request_logs.error_reason）。
// 把原始错误文案 + HTTP 状态 + 错误来源收敛到固定分类，供错误诊断按类聚合。
package app

import "strings"

// 错误原因分类常量（落 request_logs.error_reason）
const (
	ErrReasonUpstreamTimeout      = "upstream_timeout"
	ErrReasonUpstreamRateLimit    = "upstream_rate_limit"
	ErrReasonUpstreamAuth         = "upstream_auth"
	ErrReasonUpstreamModelMissing = "upstream_model_not_found"
	ErrReasonUpstreamError        = "upstream_error"
	ErrReasonClientCancel         = "client_cancel"
	ErrReasonLocalBlock           = "local_block"
	ErrReasonNoSource             = "no_source"
	ErrReasonEmpty                = "empty"
)

// errorReasonContains 任一关键词命中即真（s 已转小写）
func errorReasonContains(s string, words ...string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// NormalizeErrorReason 归一化错误原因；成功请求（无错误且状态 < 400）返回空串。
//
// 判定顺序有讲究：先判客户端主动取消与空流，再判无源/本地拦截，
// 最后才按上游状态码与关键词归类，避免「平台侧包装文案」把上游错误吞成 local_block。
func NormalizeErrorReason(errMsg string, httpStatus int, errorSource string) string {
	s := strings.ToLower(strings.TrimSpace(errMsg))
	if s == "" && httpStatus < 400 && errorSource != ErrSourceNetwork {
		return ""
	}
	// 客户端主动断开/取消
	if errorReasonContains(s, "context canceled", "client disconnected", "client aborted",
		"客户端断开", "客户端取消", "broken pipe", "connection reset") {
		return ErrReasonClientCancel
	}
	// 上游 2xx 但空流 / 零内容 / 空回答
	if errorReasonContains(s, "空流", "零内容", "空回答", "empty", "no content") {
		return ErrReasonEmpty
	}
	// 没有可用源/密钥（选源阶段失败）
	if errorReasonContains(s, "无可用", "没有可用", "无源", "no_source", "未命中源") {
		return ErrReasonNoSource
	}
	// 本地拦截：内容安全/风控/权限/限流闸门/参数预处理
	if errorReasonContains(s, "本地", "内容安全", "风控", "拦截", "moderation", "content_blocked",
		"权限不足", "未授权调用", "concurrency_limit", "rpm_limit", "tpm_limit",
		"并发请求数已达上限", "今日请求上限", "模型权限", "预处理未通过") ||
		errorSource == ErrSourcePlatform {
		return ErrReasonLocalBlock
	}
	// 上游限流 / 额度耗尽
	if httpStatus == 429 || errorReasonContains(s, "rate limit", "too many requests", "限流", "quota", "额度耗尽", "额度用尽") {
		return ErrReasonUpstreamRateLimit
	}
	// 上游鉴权失败
	if httpStatus == 401 || httpStatus == 403 ||
		errorReasonContains(s, "unauthorized", "invalid api key", "authentication", "鉴权", "凭据", "api key") {
		return ErrReasonUpstreamAuth
	}
	// 上游模型不存在
	if httpStatus == 404 || errorReasonContains(s, "model_not_found", "model not found", "模型不存在",
		"does not exist", "unknown model", "no such model") {
		return ErrReasonUpstreamModelMissing
	}
	// 上游超时
	if errorReasonContains(s, "timeout", "timed out", "deadline exceeded", "超时") {
		return ErrReasonUpstreamTimeout
	}
	return ErrReasonUpstreamError
}
