// 上游错误脱敏：把 URL 里的 query 抹掉，避免上游凭据随 *url.Error 外泄。
//
// 背景（2026-12-07 全仓审查）：豆包协议把会话凭据 msToken 拼进请求 URL 的
// query（doubao.go doubaoBuildURL）。http.Client.Do 失败时返回的 *url.Error
// 文本形如 `Post "<完整URL>": <原因>`，net/http 只擦 URL 里的 userinfo 密码，

// **query 原样保留**。这条字符串会经 request_logs.error_message 一路落到用户
// 日志页，终端用户一次上游超时就能读到自己所用上游账号的会话凭据。
//
// 这里在**错误产生处**（ForwardOnceCtx 的失败出口）统一收口：只保留
// scheme+host+path，query/fragment 一律替换为 ***；非 URL 文本原样返回，

// 不误伤普通错误文案。（用户端日志已不再下发错误原文，管理员端仍可见脱敏结果。）
package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
)

// redactURL 把 URL 的 query/fragment 抹成 ***，只保留 scheme+host+path。
//
// 不是合法 URL（缺 scheme 或 host）的文本原样返回——调用方也会传入普通错误
// 文案，不能把它们误当成 URL 改写。
func redactURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return raw
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return raw
	}
	var b strings.Builder
	b.WriteString(u.Scheme)
	b.WriteString("://")
	b.WriteString(u.Host)
	b.WriteString(u.EscapedPath())
	if u.RawQuery != "" || u.ForceQuery {
		b.WriteString("?***")
	}
	if u.Fragment != "" {
		b.WriteString("#***")
	}
	return b.String()
}

// redactURLError 把 *url.Error 里的 URL 脱敏后再包装，其余错误原样返回。
//
// 保留原始 Err 作为内层错误，使 errors.Is/As（如 context.DeadlineExceeded、
// context.Canceled）在脱敏后仍能穿透匹配，不影响上层的取消/超时判定。
func redactURLError(err error) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return &url.Error{Op: ue.Op, URL: redactURL(ue.URL), Err: ue.Err}
	}
	return err
}

// upstreamErrorMaxRunes 上游错误体写入日志/载荷的截断上限（按 rune）
const upstreamErrorMaxRunes = 4096

// RedactJSONForLog 对 JSON 文本做落盘/落库前的集中脱敏（阶段 8 T8.17）。
//
// 键名命中凭据类（api_key/authorization/password/token/secret/cookie/x-api-key 等）
// 整值替换为 [REDACTED]；messages 数组只保留条数与内容 sha256 前 12 位，不落完整提示词；
// 其余字符串走 RedactText。非法 JSON 退化为自由文本脱敏。输出为单行紧凑 JSON。
func RedactJSONForLog(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return raw
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return RedactText(raw)
	}
	red := redactJSONValue(v)
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(red); err != nil {
		return RedactText(raw)
	}
	return strings.TrimRight(b.String(), "\n")
}

// isRedactJSONKey 判断 JSON 键名是否属于凭据类。
//
// 复用 isSensitiveFieldKey，但排除 token 计数类字段（prompt_tokens/max_tokens 等），
// 它们不是凭据，误抹掉会让排障失去用量信息。
func isRedactJSONKey(k string) bool {
	lk := strings.ToLower(strings.TrimSpace(k))
	if lk == "" {
		return false
	}
	if lk == "max_tokens" || lk == "max_completion_tokens" || lk == "token_count" || strings.HasSuffix(lk, "_tokens") {
		return false
	}
	return isSensitiveFieldKey(lk)
}

// redactJSONValue 递归脱敏 JSON 值：凭据键整值替换，messages 数组转摘要。
func redactJSONValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if isRedactJSONKey(k) {
				out[k] = RedactedPlaceholder
				continue
			}
			if strings.EqualFold(strings.TrimSpace(k), "messages") {
				if _, ok := val.([]any); ok {
					out[k] = summarizeMessagesForLog(val)
					continue
				}
			}
			out[k] = redactJSONValue(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = redactJSONValue(x)
		}
		return out
	case string:
		return RedactText(t)
	default:
		return t
	}
}

// summarizeMessagesForLog 提示词摘要：只给条数与 sha256 前 12 位，不落正文。
func summarizeMessagesForLog(v any) string {
	raw, _ := json.Marshal(v)
	sum := sha256.Sum256(raw)
	h := hex.EncodeToString(sum[:])
	if len(h) > 12 {
		h = h[:12]
	}
	n := 0
	if arr, ok := v.([]any); ok {
		n = len(arr)
	}
	return "(已脱敏)条数=" + Itoa(n) + " sha256=" + h
}

// RedactUpstreamError 上游错误体/错误摘要落盘前脱敏：复用 RedactText 去凭据，
// 控制字符转义为单行，并截断到 upstreamErrorMaxRunes（按 rune，补省略号）。
func RedactUpstreamError(raw string) string {
	if raw == "" {
		return ""
	}
	return SanitizeLogText(raw, upstreamErrorMaxRunes)
}

// redactPayloadPtrs 对载荷指针做脱敏并返回新副本，不改调用方字符串。
func redactPayloadPtrs(body, errorBody *string) (*string, *string) {
	var b, e *string
	if body != nil {
		v := RedactJSONForLog(*body)
		b = &v
	}
	if errorBody != nil {
		v := RedactUpstreamError(*errorBody)
		e = &v
	}
	return b, e
}
