// 管理端请求日志路由分发；查询、渲染、分组与清理分在 admin-logs-*.go。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminLogs 请求日志路由分发
func (s *Server) adminLogs(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "logs":
		s.adminLogsList(w, r)
	case "logs_session":
		s.adminLogSessionRows(w, r)
	case "logs_purge":
		s.adminLogsPurge(w, r)
	case "log_payload":
		s.adminLogPayload(w, r)
	}
}

// adminLogsList 请求日志列表（分页 + 筛选 + 按时间窗口分组）
func (s *Server) adminLogsList(w http.ResponseWriter, r *http.Request) {
	// 参数与 PHP api/admin-routes/logs.php 对齐：per=30，支持 status/source/key/q/group
	page := app.MaxInt(1, app.AtoiSafe(r.URL.Query().Get("page")))
	const per = 30

	// 分组方式：none=不分组（每行一组）；session=按会话折叠（绘图 ID）；
	// 10m/1h/1d=按时间窗口聚合
	fGroup := strings.TrimSpace(r.URL.Query().Get("group"))
	if fGroup != "10m" && fGroup != "1h" && fGroup != "1d" && fGroup != "session" {
		fGroup = "none"
	}
	winSize := map[string]int64{"10m": 600, "1h": 3600, "1d": 86400}[fGroup]

	whereSQL, args := s.logFilter(r)

	// 分页口径（2026-12-09 修）：合并模式下 total/pages/LIMIT 全部按**组**算。
	//
	// 旧实现先取 30 条原始记录、再合并，于是选「每天」时 30 条通常同组，
	// 每页只剩一行；而 total 却是记录条数，页码与内容对不上。
	var rows []map[string]any
	var total int
	var sessionGroups []map[string]any
	if fGroup == "session" {
		// 会话折叠：先对组分页，只返回摘要；明细在展开某段对话时再按需取。
		// 计数必须带上筛选参数：否则带条件时会因占位符缺参查失败，
		// total 恒为 0，分页只剩一页（筛选后页码失效）。
		total = s.logSessionCount(whereSQL, args)
		keys := s.logSessionKeys(whereSQL, args, per, page)
		if keys == nil {
			apiErr(w, "查询失败", 500)
			return
		}
		sessionGroups = s.logSessionSummaries(whereSQL, args, keys)
	} else if winSize > 0 {
		total = s.logGroupCount(whereSQL, winSize)
		keys := s.logGroupKeys(whereSQL, args, winSize, per, page)
		rows = s.logRowsOfGroups(whereSQL, args, winSize, keys)
		if rows == nil {
			apiErr(w, "查询失败", 500)
			return
		}
	} else {
		total = s.logCount(whereSQL, args)
		rows = s.logQueryRows(whereSQL, args, per, page)
		if rows == nil {
			apiErr(w, "查询失败", 500)
			return
		}
	}

	var groups []map[string]any
	if fGroup == "session" {
		groups = sessionGroups
	} else {
		list := logRowsToMaps(rows)
		groups = logGroupByWindow(list, winSize)
	}

	pages := (total + per - 1) / per
	if pages < 1 {
		pages = 1
	}
	srcOpts, keyOpts := s.logFilterOptions()

	// 字段名与 PHP 完全一致：前端 admin-logs.js 读 groups/group/pages/total/
	// payload_log/payload_alert/sources/keys，缺任何一个日志页都渲染不出来。
	apiOK(w, map[string]any{
		"groups":        groups,
		"group":         fGroup,
		"total":         total,
		"page":          page,
		"pages":         pages,
		"payload_log":   s.App.SettingInt("payload_log", 0),
		"payload_alert": s.App.PayloadAlertGet(),
		"sources":       srcOpts,
		"keys":          keyOpts,
	})
}
