// 管理端请求日志路由分发。
//
// 从 admincore.go 拆出（原 adminLogs 单函数 276 行、admincore.go 2076 行，均超硬上限）。
// 逻辑本体按职责拆在 admin-logs-*.go：
//   - admin-logs-query.go：筛选条件、计数、明细查询、下拉选项
//   - admin-logs-render.go：明细行 → 前端契约字段
//   - admin-logs-group.go：按时间窗口聚合
//   - admin-logs-maintain.go：清理与载荷查看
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
	if fGroup == "session" {
		// 会话折叠：与窗口合并同理，先在库里对**组**分页，再取本页明细。
		total = s.logSessionCount(whereSQL)
		keys := s.logSessionKeys(whereSQL, args, per, page)
		rows = s.logRowsOfSessions(whereSQL, args, keys)
		if rows == nil {
			apiErr(w, "查询失败", 500)
			return
		}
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

	list := logRowsToMaps(rows)
	var groups []map[string]any
	if fGroup == "session" {
		groups = logGroupBySession(list)
	} else {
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
		"payload_alert": nil,
		"sources":       srcOpts,
		"keys":          keyOpts,
	})
}
