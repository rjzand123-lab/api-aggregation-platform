// 阶段 7 T7.12：管理操作审计查询（管理端只读）。
//
// route=audit_ops（分页/筛选），route=audit_ops_detail（单条）。
// 与 adminauditlogs.go（资金审计账本）区分：这类钱，这类管理动作。
// 权限校验由 handleAdminAPI 的 RBAC 链负责：audit_* → audit:read。

//
// 本文件**只读**：admin_audit_logs 只增不删，代码里不提供删除/修改入口。

package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// auditOpsPerPage 管理操作审计每页条数
const auditOpsPerPage = 50

// adminAuditOps 管理操作审计列表（只读，分页 + 筛选）
//
// 入参：admin_id / route / result(0|1) / method / ip / request_id / q / page
// 出参：{logs, total, page, pages, limit}
func (s *Server) adminAuditOps(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	where := "1=1"
	args := []any{}

	if aid := queryInt(r, "admin_id"); aid > 0 {
		where += " AND admin_id = ?"
		args = append(args, aid)
	}
	if route := strings.TrimSpace(q.Get("route")); route != "" {
		if len(route) > 64 {
			route = route[:64]
		}
		where += " AND route = ?"
		args = append(args, route)
	}
	// result：只有显式传 "0"/"1" 才过滤（空 = 全部）
	if res := strings.TrimSpace(q.Get("result")); res == "0" || res == "1" {
		where += " AND result = ?"
		args = append(args, app.AtoiSafe(res))
	}
	if method := strings.TrimSpace(q.Get("method")); method != "" {
		where += " AND method = ?"
		args = append(args, strings.ToUpper(method))
	}
	if ip := strings.TrimSpace(q.Get("ip")); ip != "" {
		where += " AND client_ip = ?"
		args = append(args, ip)
	}
	if rid := strings.TrimSpace(q.Get("request_id")); rid != "" {
		where += " AND request_id = ?"
		args = append(args, rid)
	}
	if kw := strings.TrimSpace(q.Get("q")); kw != "" {
		if len(kw) > 64 {
			kw = kw[:64]
		}
		like := "%" + kw + "%"
		where += " AND (admin_username LIKE ? OR target_id LIKE ? OR detail LIKE ? OR error_message LIKE ?)"
		args = append(args, like, like, like, like)
	}

	page := queryInt(r, "page")
	if page < 1 {
		page = 1
	}
	limit := auditOpsPerPage

	total := 0
	if row, err := s.App.DB.QueryRow(
		"SELECT COUNT(*) c FROM admin_audit_logs WHERE "+where, args...); err == nil {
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
		`SELECT id, admin_id, admin_username, route, method, target_type, target_id, result,
		        error_message, client_ip, user_agent, request_id, detail, created_at
		 FROM admin_audit_logs WHERE `+where+` ORDER BY id DESC LIMIT ? OFFSET ?`, listArgs...)
	if err != nil {
		apiErr(w, "查询管理操作审计失败", 500)
		return
	}
	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, auditOpsRowMap(row))
	}
	apiOK(w, map[string]any{
		"logs": list, "total": total, "page": page, "pages": pages, "limit": limit,
	})
}

// adminAuditOpsDetail 单条管理操作审计（按 id）
func (s *Server) adminAuditOpsDetail(w http.ResponseWriter, r *http.Request) {
	id := queryInt(r, "id")
	if id <= 0 {
		apiErr(w, "请提供 id", 400)
		return
	}
	row, err := s.App.DB.QueryRow(
		`SELECT id, admin_id, admin_username, route, method, target_type, target_id, result,
		        error_message, client_ip, user_agent, request_id, detail, created_at
		 FROM admin_audit_logs WHERE id = ? LIMIT 1`, id)
	if err != nil {
		apiErr(w, "审计记录不存在", 404)
		return
	}
	apiOK(w, map[string]any{"log": auditOpsRowMap(row)})
}

// auditOpsRowMap 一行审计 → 前端字段（null 安全）
func auditOpsRowMap(row map[string]any) map[string]any {
	return map[string]any{
		"id":             appInt(row, "id"),
		"admin_id":       appInt(row, "admin_id"),
		"admin_username": strOf(row, "admin_username"),
		"route":          strOf(row, "route"),
		"method":         strOf(row, "method"),
		"target_type":    strOf(row, "target_type"),
		"target_id":      strOf(row, "target_id"),
		"result":         appInt(row, "result"),
		"error_message":  strOf(row, "error_message"),
		"client_ip":      strOf(row, "client_ip"),
		"user_agent":     strOf(row, "user_agent"),
		"request_id":     strOf(row, "request_id"),
		"detail":         strOf(row, "detail"),
		"created_at":     strOf(row, "created_at"),
	}
}
