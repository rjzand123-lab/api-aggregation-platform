// 本文件由 userapi.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"time"

	"aiapigo/internal/app"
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

// clientIP 限速/注册/签到/兑换用的客户端 IP —— **必须不可伪造**
//
// 2026-11-29 修复（P0 实测复现）：本函数原先无条件采信 CF-Connecting-IP /
// X-Forwarded-For。而 nginx 的 set_real_ip_from 并未被任何 vhost include，
// 应用收到的就是客户端原始伪造值 → 攻击者每次换一个伪造头就能让
// rate_counters 的 key 每次不同，登录限速完全失效（实测 7 次全部 401，
// 伪造固定值时才在第 6 次 429）。
//
// 现在统一走 app.ResolveClientIP：只有来源地址落在受信 CDN/代理网段
// （cdn_mode=cloudflare/proxy + cdn_trusted_cidrs）时才采信透传头，
// 否则一律用 RemoteAddr。这与自用模式守卫（selfuseguard.go）同一口径，
// 全项目只有这一套「真实 IP」判定。
//
// 为什么保留包级函数名而不改成 (s *Server) 方法：调用点有 11 处，改成
// 方法要给每处加 s. 前缀，纯机械改动但会把 diff 放大；薄封装即可。
// 当前 Server 通过 RegisterErrLogger（New 时注册）拿到，它同时是包级
// 函数访问 *App 的唯一入口。取不到时降级为只认 RemoteAddr —— 宁严勿宽，
// 绝不回退到「采信任意转发头」。
func clientIP(r *http.Request) string {
	s := errLoggerInstance.get()
	if s == nil || s.App == nil {
		return app.IPNormalize(r.RemoteAddr)
	}
	return app.ResolveClientIP(r.Header, r.RemoteAddr, s.App, nil)
}

var _ = json.Marshal
