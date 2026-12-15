// 个人中心登录日志：只看自己的登录记录（成功与失败）。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// userLoginLogs 当前用户的登录日志，按时间倒序分页。
// 只按 sess.UID 过滤，不接受外部 user_id 参数，避免越权看别人的记录。
func (s *Server) userLoginLogs(w http.ResponseWriter, r *http.Request, sess *session) {
	page := app.MaxInt(1, app.AtoiSafe(r.URL.Query().Get("page")))
	const per = 30
	total := 0
	if row, err := s.App.DB.QueryRow("SELECT COUNT(*) c FROM login_logs WHERE user_id = ? AND kind = 'user'", sess.UID); err == nil {
		total = intOfAny(row, "c")
	}
	rows, err := s.App.DB.Query(
		`SELECT id, username, success, reason, client_ip, client_ip_direct, client_ip_forwarded, ip_via, created_at
		   FROM login_logs WHERE user_id = ? AND kind = 'user'
		  ORDER BY id DESC LIMIT ? OFFSET ?`, sess.UID, per, (page-1)*per)
	if err != nil {
		apiErr(w, "查询失败", 500)
		return
	}
	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, map[string]any{
			"id":               appInt(row, "id"),
			"username":         strOf(row, "username"),
			"success":          appInt(row, "success") == 1,
			"reason":           strOf(row, "reason"),
			"client_ip":        strOf(row, "client_ip"),
			"client_ip_direct": strOf(row, "client_ip_direct"),
			"ip_forwarded":     strOf(row, "client_ip_forwarded"),
			"ip_via":           strOf(row, "ip_via"),
			"created_at":       strOf(row, "created_at"),
		})
	}
	pages := (total + per - 1) / per
	if pages < 1 {
		pages = 1
	}
	apiOK(w, map[string]any{"list": list, "total": total, "page": page, "pages": pages, "per": per})
}