// 统一错误结构：ErrorKind 常量、Error/UpstreamError 与按入站协议输出对外形状。
package proto

import "fmt"

// ErrorKind 错误大类
type ErrorKind string

const (
	KindAuth           ErrorKind = "auth"
	KindRateLimit      ErrorKind = "rate_limit"
	KindInvalidRequest ErrorKind = "invalid_request"
	KindUpstream       ErrorKind = "upstream"
	KindUnsupported    ErrorKind = "unsupported"
	KindTimeout        ErrorKind = "timeout"
	KindCanceled       ErrorKind = "canceled"
	KindInternal       ErrorKind = "internal"
)

// 校验错误码（Validate 使用，便于断言）
const (
	CodeInvalidRole           = "invalid_role"
	CodeEmptyMessage          = "empty_message"
	CodeInvalidPart           = "invalid_part"
	CodeMissingToolResult     = "missing_tool_result"
	CodeMissingToolCall       = "missing_tool_call"
	CodeDuplicateToolCallID   = "duplicate_tool_call_id"
	CodeUnsupportedMultiModal = "unsupported_multimodal"
	CodeUnsupportedTools      = "unsupported_tools"
	CodeUnsupportedStream     = "unsupported_stream"
)

// 通用脱敏文案：Message 为空或属于内部错误时的兜底
const (
	defaultInternalMessage = "服务内部错误，请稍后重试"
	defaultUpstreamMessage = "上游服务暂时不可用，请稍后重试"
	defaultUnknownMessage  = "请求无法完成，请稍后重试"
)

// UpstreamError 上游原始错误（仅内部记录，不直接输出给客户端）
type UpstreamError struct {
	Status int
	Body   string
}

// Error 统一错误；Message 为对外脱敏文案
type Error struct {
	Kind       ErrorKind
	Code       string
	Message    string
	HTTPStatus int
	Upstream   *UpstreamError
	RequestID  string
}

// Error 实现 error 接口
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	msg := e.Message
	if msg == "" {
		msg = defaultMessage(e.Kind)
	}
	if e.Code != "" {
		return fmt.Sprintf("%s: %s (%s)", e.Kind, msg, e.Code)
	}
	return fmt.Sprintf("%s: %s", e.Kind, msg)
}

// defaultStatus 各类错误在未显式指定 HTTP 状态时的默认值
func defaultStatus(kind ErrorKind) int {
	switch kind {
	case KindInvalidRequest:
		return 400
	case KindAuth:
		return 401
	case KindRateLimit:
		return 429
	case KindUnsupported:
		return 501
	case KindTimeout:
		return 504
	case KindCanceled:
		return 499
	case KindUpstream:
		return 502
	case KindInternal:
		return 500
	}
	return 500
}

// defaultMessage 各种错误在文案缺失时的脱敏兜底
func defaultMessage(kind ErrorKind) string {
	switch kind {
	case KindInternal:
		return defaultInternalMessage
	case KindUpstream, KindTimeout, KindCanceled:
		return defaultUpstreamMessage
	}
	return defaultUnknownMessage
}

// isOpenAIFamily 判断是否按 OpenAI 形状输出（openai-chat / openai-responses / openai 及别名）
func isOpenAIFamily(protocol string) bool {
	if d, ok := Lookup(protocol); ok {
		return d.Name == "openai-chat" || d.Name == "openai-responses" || d.Name == "openai"
	}
	return false
}

// isAnthropicFamily 判断是否按 Anthropic 形状输出（anthropic-messages / anthropic 及别名）
func isAnthropicFamily(protocol string) bool {
	if d, ok := Lookup(protocol); ok {
		return d.Name == "anthropic-messages" || d.Name == "anthropic"
	}
	return false
}

// ForClient 按入站协议给出对外状态码与错误体（永不输出 Upstream 原文）
func (e *Error) ForClient(protocol string) (int, map[string]any) {
	if e == nil {
		e = &Error{Kind: KindInternal}
	}
	status := e.HTTPStatus
	if status <= 0 {
		status = defaultStatus(e.Kind)
	}
	msg := e.Message
	if msg == "" || e.Kind == KindInternal {
		msg = defaultMessage(e.Kind)
	}
	kind := string(e.Kind)
	code := e.Code
	if code == "" {
		code = kind
	}
	switch {
	case isOpenAIFamily(protocol):
		return status, map[string]any{"error": map[string]any{
			"message": msg, "type": kind, "code": code,
		}}
	case isAnthropicFamily(protocol):
		return status, map[string]any{
			"type":  "error",
			"error": map[string]any{"type": kind, "message": msg},
		}
	}
	return status, map[string]any{"ok": false, "error": map[string]any{
		"code": code, "message": msg,
	}}
}
