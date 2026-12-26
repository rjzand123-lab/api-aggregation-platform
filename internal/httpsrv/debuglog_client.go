// 前端 JS 报错的服务端落盘入口（2026-12-08）：debug_report 写 debug.log，
// 刷新后仍在。仅管理端路由、字段截断（msg 500 / raw 4000）、不落请求体与凭据。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
	"aiapigo/internal/observability"
)

// adminDebugReport debug_report 路由分支：把前端 JS 报错写进 debug.log
func (s *Server) adminDebugReport(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	msg := app.TruncRunesEllipsis(strOf(body, "msg"), 500)
	if msg == "" {
		apiErr(w, "缺少 msg", 400)
		return
	}
	screen := app.TruncRunesEllipsis(strOf(body, "screen"), 40)
	if screen == "" {
		screen = screenFromPath(r)
	}
	s.AppendDebugLog(DebugLogEntry{
		RequestID: observability.RequestIDFrom(r.Context()),
		Level:     "ERROR",
		Screen:    screen,
		// 前缀标明来源，与后端 4xx/5xx 记录区分开：排查时一眼能看出
		// 「这条是浏览器里抛的」而不是服务端回的
		Action: "js:" + app.TruncRunesEllipsis(strOf(body, "action"), 40),
		Method: r.Method,
		Path:   app.TruncRunesEllipsis(strOf(body, "path"), 200),
		Status: 0, // 前端异常没有 HTTP 状态码
		Msg:    msg,
		Raw:    app.TruncRunesEllipsis(strOf(body, "raw"), 4000),
		Stack:  app.TruncRunesEllipsis(strOf(body, "stack"), 4000),
	})
	apiOK(w, map[string]any{})
}

// adminDebugLogic debug_logic 路由分支：前端「逻辑异常」（接口成功但功能
// 未生效、或界面只弹了失败提示）写 debug.log 的 LOGIC 组，action 以 logic: 开头。
func (s *Server) adminDebugLogic(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	msg := app.TruncRunesEllipsis(strOf(body, "msg"), 500)
	if msg == "" {
		apiErr(w, "缺少 msg", 400)
		return
	}
	screen := app.TruncRunesEllipsis(strOf(body, "screen"), 40)
	if screen == "" {
		screen = screenFromPath(r)
	}
	s.AppendDebugLog(DebugLogEntry{
		RequestID: observability.RequestIDFrom(r.Context()),
		Level:     "LOGIC",
		Screen:    screen,
		Action:    "logic:" + app.TruncRunesEllipsis(strOf(body, "action"), 40),
		Method:    r.Method,
		Path:      app.TruncRunesEllipsis(strOf(body, "path"), 200),
		Msg:       msg,
		Raw:       app.TruncRunesEllipsis(strOf(body, "raw"), 4000),
	})
	apiOK(w, map[string]any{})
}
