// 用户端调试路由（2026-12-24）：debug_status 只读开关状态；
// debug_logic 上报逻辑异常（LOGIC 级，带节流）；debug_report 上报 JS 异常。
// 字段截断、不落请求体与凭据、读接口只回是否开启。
package httpsrv

import (
	"net/http"
	"sync/atomic"

	"aiapigo/internal/app"
)

// userDebugLogicCount 全进程逻辑异常上报计数（只做限流，不需要精确）
var userDebugLogicCount atomic.Int64

// userDebugStatus 用户端调试开关（只读，返回与 debug_status 同字段）
func (s *Server) userDebugStatus(w http.ResponseWriter, _ *http.Request) {
	flagOn := s.App.RuntimeDebugOn()
	apiOK(w, map[string]any{
		"enabled": app.BoolInt(s.App.Cfg.Debug || flagOn),
	})
}

// userDebugLogic 用户端前端逻辑异常上报（LOGIC 级写入 debug.log）
// 限流：同一个进程每分钟最多 120 条，超出直接丢弃（排查工具不能变成故障源）。
func (s *Server) userDebugLogic(w http.ResponseWriter, r *http.Request) {
	if userDebugLogicCount.Add(1)%120 > 119 {
		apiOK(w, map[string]any{})
		return
	}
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
	s.AppendDebugLog(DebugLogEntry{
		Level:  "LOGIC",
		Screen: app.TruncRunesEllipsis(strOf(body, "screen"), 40),
		Action: "logic:user",
		Method: r.Method,
		Path:   app.TruncRunesEllipsis(strOf(body, "path"), 200),
		Msg:    msg,
		Raw:    app.TruncRunesEllipsis(strOf(body, "raw"), 4000),
	})
	apiOK(w, map[string]any{})
}

// userDebugReport 用户端前端 JS 运行时异常上报
func (s *Server) userDebugReport(w http.ResponseWriter, r *http.Request) {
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
	s.AppendDebugLog(DebugLogEntry{
		Level:  "ERROR",
		Screen: app.TruncRunesEllipsis(strOf(body, "screen"), 40),
		Action: "js:user",
		Method: r.Method,
		Path:   app.TruncRunesEllipsis(strOf(body, "path"), 200),
		Msg:    msg,
		Raw:    app.TruncRunesEllipsis(strOf(body, "raw"), 4000),
		Stack:  app.TruncRunesEllipsis(strOf(body, "stack"), 4000),
	})
	apiOK(w, map[string]any{})
}
