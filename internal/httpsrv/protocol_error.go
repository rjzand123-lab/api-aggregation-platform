// 按入站协议输出错误体形状：/v1/messages 用 Anthropic，其余 /v1 用 OpenAI，非 /v1 保持平台形状。
package httpsrv

import (
	"net/http"
	"strconv"
	"strings"
)

const (
	errorShapeAnthropic = "anthropic"
	errorShapeOpenAI    = "openai"
	errorShapePlatform  = "platform"

	// defaultErrorMessage 错误文案缺失时的兜底，避免输出空 message
	defaultErrorMessage = "请求失败，请稍后重试"
	defaultErrorType    = "invalid_request_error"
)

// errorShapeForPath 按请求路径判定错误形状：
// /v1/messages 及其子路径（排除 /v1/messagesX）走 anthropic，
// /v1 与 /v1/* 走 openai，其余路径保持既有平台形状。
func errorShapeForPath(path string) string {
	p := strings.ToLower(strings.TrimSpace(path))
	if p == "/v1/messages" || strings.HasPrefix(p, "/v1/messages/") {
		return errorShapeAnthropic
	}
	if p == "/v1" || strings.HasPrefix(p, "/v1/") {
		return errorShapeOpenAI
	}
	return errorShapePlatform
}

// writeProtocolError 按入站协议写出错误响应。
// errType 为空或非法时按状态码派生；message 为空时用固定兜底文案；
// OpenAI 形状的 code 为空时取 HTTP 状态码字符串（与 clientAPIError 一致）。
func writeProtocolError(w http.ResponseWriter, r *http.Request, status int, errType, code, message string) {
	if status <= 0 {
		status = http.StatusInternalServerError
	}
	msg := strings.TrimSpace(message)
	if msg == "" {
		msg = defaultErrorMessage
	}
	typ := normalizeErrorType(errType, status)
	shape := errorShapePlatform
	if r != nil {
		shape = errorShapeForPath(r.URL.Path)
	}
	switch shape {
	case errorShapeAnthropic:
		anthropicAPIError(w, status, msg, typ)
	case errorShapeOpenAI:
		if code == "" {
			code = strconv.Itoa(status)
		}
		writeJSON(w, status, errorResponse{Error: errorBody{Message: msg, Type: typ, Code: code}})
	default:
		apiErr(w, msg, status)
	}
}

// normalizeErrorType 校验并归一 error.type：空/超长/含非法字符时按状态码派生，
// 绝不把任意外部字符串原样回显成 error.type。
func normalizeErrorType(typ string, status int) string {
	typ = strings.TrimSpace(typ)
	if typ == "" || len(typ) > 64 || !isErrorTypeToken(typ) {
		typ = errorTypeForStatus(status)
	}
	if typ == "" {
		typ = defaultErrorType
	}
	return typ
}

// isErrorTypeToken 只允许机器码常见字符（小写字母、数字、下划线、短横线、点）。
func isErrorTypeToken(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.'
		if !ok {
			return false
		}
	}
	return true
}
