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
// 不误伤普通错误文案。展示侧（httpsrv.userLogSafeError）另有第二层兜底。
package app

import (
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
