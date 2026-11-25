// 本文件由 userapi.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// errBody 错误响应体（用户端形状，PHP api_err 输出 ok,error）
type errBody struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
	// Debug 仅调试开启时出现，与 PHP api_err 保持兼容（PHP 不输出该字段）
	Debug map[string]any `json:"debug,omitempty"`
}

// apiOK 成功响应
func apiOK(w http.ResponseWriter, data any) {
	writeJSON(w, http.StatusOK, okBody{OK: true, Data: data})
}

// apiErr 错误响应
//
// 注意：PHP 侧把 404 统一降级为 400 —— 因为 nginx 的 error_page 404 会把响应体
// 换成 HTML 错误页，前端拿不到 JSON 文案。Go 侧不再有这个问题，
// 但为保持前端行为一致（它按 code 判断），仍沿用 400。
//
// 调试开关打开时额外带 debug 字段（调用点 + 堆栈），生产默认不带。
//
// 身份收口：只有「来自管理端」的响应才附调试详情。普通用户触发 5xx
// 只看到友好文案——否则任何登录用户都能拿到内部函数名与行号。
func apiErr(w http.ResponseWriter, msg string, code int) {
	if code == 404 {
		code = 400
	}
	// 5xx 才附调试信息：4xx 是客户端问题，堆栈对排查没有价值还泄露内部结构
	var dbg map[string]any
	if code >= 500 {
		// debugAdminOnly 为关时（单机自排查）保持旧行为；为开时仅管理端可见
		if !DebugAdminOnly() || isAdminWriter(w) {
			dbg = errDebug(msg)
		}
	}
	writeJSON(w, code, errBody{OK: false, Error: msg, Debug: dbg})
}

func appInt(m map[string]any, k string) int {
	return intOfAny(m, k)
}

func sessionID(r *http.Request, kind string) string {
	name := userCookieName
	if kind == "admin" {
		name = adminCookieName
	}
	if c, err := r.Cookie(name); err == nil {
		return c.Value
	}
	return ""
}

func nullableInt(m map[string]any, k string) *int {
	v, ok := m[k]
	if !ok || v == nil {
		return nil
	}
	n := intOfAny(m, k)
	return &n
}

func defaultStr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// ---------------------------------------------------------------- 限速

func (s *Server) throttleKey(action, ip string) string {
	// 15 分钟窗口
	window := time.Now().Truncate(15 * time.Minute).Format("2006010215")
	return "thr:" + action + ":" + ip + ":" + window
}

func (s *Server) throttleLocked(action, ip string) bool {
	row, err := s.App.DB.QueryRow(
		"SELECT count FROM rate_counters WHERE ckey = ? AND period = ?", s.throttleKey(action, ip), "win")
	if err != nil {
		return false
	}
	return intOfAny(row, "count") >= 5
}

func (s *Server) throttleFail(action, ip string) {
	s.App.ThrottleFail(s.throttleKey(action, ip))
}

func (s *Server) throttleClear(action, ip string) {
	s.App.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", s.throttleKey(action, ip))
}

func clientIP(r *http.Request) string {
	if v := r.Header.Get("CF-Connecting-IP"); v != "" {
		return strings.TrimSpace(v)
	}
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		if i := strings.Index(v, ","); i > 0 {
			return strings.TrimSpace(v[:i])
		}
		return strings.TrimSpace(v)
	}
	if i := strings.LastIndex(r.RemoteAddr, ":"); i > 0 {
		return r.RemoteAddr[:i]
	}
	return r.RemoteAddr
}

var _ = json.Marshal
