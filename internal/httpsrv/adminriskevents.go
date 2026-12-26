// 阶段 7 T7.11：风险事件查询（管理端只读）。
//
// route=risk_events（分页/筛选），route=risk_event_detail（单条）。
// 权限校验由 handleAdminAPI 的 RBAC 链负责（perm 显式标 risk:read），
// 本文件不做权限判断。

//
// 风险事件的**写入**是异步批量落库的（app/riskevent.go），所以列表里
// 可能比实际命中晚最多 1 秒——这是刻意取舍：风控不能拖慢请求路径。

package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// riskEventsPerPage 风险事件每页条数（比资金账本小：一行 detail 可能很长）
const riskEventsPerPage = 30

// adminRiskEvents 风险事件列表（只读，分页 + 筛选）
//
// 入参：type / severity / key_id / user_id / action / q / page
// 出参：{events, total, page, pages, limit}
func (s *Server) adminRiskEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	where := "1=1"
	args := []any{}

	// 类型白名单：只接受 §3.3 的五种事件类型，未知值忽略（筛选器存了旧值
	// 不该让整页空白），与 adminAuditLogs 的处理口径一致
	if typ := strings.TrimSpace(q.Get("type")); typ != "" {
		switch typ {
		case app.RiskEventKeyLeak, app.RiskEventAbnormalSpend, app.RiskEventIPViolation,
			app.RiskEventReplay, app.RiskEventBruteForce:
			where += " AND event_type = ?"
			args = append(args, typ)
		}
	}
	if sev := queryInt(r, "severity"); sev > 0 && sev <= 3 {
		where += " AND severity = ?"
		args = append(args, sev)
	}
	if kid := queryInt(r, "key_id"); kid > 0 {
		where += " AND client_key_id = ?"
		args = append(args, kid)
	}
	if uid := queryUserID(r); uid > 0 {
		where += " AND user_id = ?"
		args = append(args, uid)
	}
	if act := strings.TrimSpace(q.Get("action")); act != "" {
		switch act {
		case app.RiskActionNone, app.RiskActionAlert, app.RiskActionDisableKey, app.RiskActionBlockIP:
			where += " AND action_taken = ?"
			args = append(args, act)
		}
	}
	if kw := strings.TrimSpace(q.Get("q")); kw != "" {
		if len(kw) > 64 {
			kw = kw[:64]
		}
		like := "%" + kw + "%"
		where += " AND (detail LIKE ? OR client_ip LIKE ?)"
		args = append(args, like, like)
	}

	page := queryInt(r, "page")
	if page < 1 {
		page = 1
	}
	limit := riskEventsPerPage

	total := 0
	if row, err := s.App.DB.QueryRow(
		"SELECT COUNT(*) c FROM risk_events WHERE "+where, args...); err == nil {
		total = intOfAny(row, "c")
	}
	pages := (total + limit - 1) / limit
	if pages < 1 {
		pages = 1
	}
	if page > pages {
		page = pages
	}
	offset := (page - 1) * limit

	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.App.DB.Query(
		`SELECT id, event_type, severity, user_id, client_key_id, source_id, request_log_id,
		        client_ip, detail, action_taken, created_at
		 FROM risk_events WHERE `+where+` ORDER BY id DESC LIMIT ? OFFSET ?`, listArgs...)
	if err != nil {
		apiErr(w, "查询风险事件失败", 500)
		return
	}
	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, map[string]any{
			"id":             appInt(row, "id"),
			"event_type":     strOf(row, "event_type"),
			"severity":       appInt(row, "severity"),
			"user_id":        app.IntPtrOf(row, "user_id"),
			"client_key_id":  app.IntPtrOf(row, "client_key_id"),
			"source_id":      app.IntPtrOf(row, "source_id"),
			"request_log_id": app.IntPtrOf(row, "request_log_id"),
			"client_ip":      strOf(row, "client_ip"),
			"detail":         strOf(row, "detail"),
			"action_taken":   strOf(row, "action_taken"),
			"created_at":     strOf(row, "created_at"),
		})
	}
	apiOK(w, map[string]any{
		"events": list, "total": total, "page": page, "pages": pages, "limit": limit,
	})
}

// adminRiskEventDetail 单条风险事件（按 id）
func (s *Server) adminRiskEventDetail(w http.ResponseWriter, r *http.Request) {
	id := queryInt(r, "id")
	if id <= 0 {
		apiErr(w, "请提供 id", 400)
		return
	}
	row, err := s.App.DB.QueryRow(
		`SELECT id, event_type, severity, user_id, client_key_id, source_id, request_log_id,
		        client_ip, detail, action_taken, created_at
		 FROM risk_events WHERE id = ? LIMIT 1`, id)
	if err != nil {
		apiErr(w, "风险事件不存在", 404)
		return
	}
	apiOK(w, map[string]any{"event": map[string]any{
		"id":             appInt(row, "id"),
		"event_type":     strOf(row, "event_type"),
		"severity":       appInt(row, "severity"),
		"user_id":        app.IntPtrOf(row, "user_id"),
		"client_key_id":  app.IntPtrOf(row, "client_key_id"),
		"source_id":      app.IntPtrOf(row, "source_id"),
		"request_log_id": app.IntPtrOf(row, "request_log_id"),
		"client_ip":      strOf(row, "client_ip"),
		"detail":         strOf(row, "detail"),
		"action_taken":   strOf(row, "action_taken"),
		"created_at":     strOf(row, "created_at"),
	}})
}
