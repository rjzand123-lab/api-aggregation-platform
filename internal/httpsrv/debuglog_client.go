// 前端 JS 报错的服务端落盘入口（2026-12-08）。
//
// ## 为什么需要它
//
// 调试浮层原本只在**当前这一页**的内存里记 JS 报错（debug-overlay.js 的
// st.localErrors）。刷新一次就全没了，而且管理员关掉页面之后没有任何
// 证据可查——「用户说点了没反应」这类问题，前端异常恰恰是唯一线索。
//
// 于是这里补一条：前端捕获到未处理异常/未处理的 Promise 拒绝时，POST 到
// debug_report，由服务端写进同一个 runtime/debug.log。这样调试浮层里的
// 「前端 JS 报错」刷新后仍在，也能在服务器上直接翻。
//
// ## 安全边界
//
//   - 只在管理端（本文件的服务端路由登记在 adminHandlers，走鉴权 + CSRF）
//   - 单条字段全部截断：msg 500 字符、raw/stack 4000 字符，避免一条报错把
//     日志撑爆（与 recoverPanic 同一口径）
//   - 不落任何请求体/凭据：前端只上报 message / 文件:行号 / 堆栈
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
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
		Level:  "ERROR",
		Screen: screen,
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
