// 阶段 8 T8.14：管理端告警接口（列表/确认/规则读取/规则保存，RBAC risk:read|write）。
package httpsrv

import (
	"net/http"
	"strconv"
	"strings"
)

// adminAlertsHandler 告警路由统一入口（按 route 分流）
func adminAlertsHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "alerts_list":
		status, limit, offset := alertListParams(r)
		list, total, err := s.App.AlertsList(status, limit, offset)
		if err != nil {
			apiErr(w, "查询告警失败："+err.Error(), 500)
			return
		}
		apiOK(w, map[string]any{"alerts": list, "total": total, "limit": limit, "offset": offset})
	case "alert_ack":
		if r.Method != http.MethodPost {
			apiErr(w, "仅支持 POST", 405)
			return
		}
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		id := appInt(body, "id")
		if id <= 0 {
			apiErr(w, "参数错误：缺少告警 id", 400)
			return
		}
		adminID := 0
		if sess != nil {
			adminID = sess.UID
		}
		if aerr := s.App.AlertAck(id, adminID); aerr != nil {
			apiErr(w, aerr.Error(), 400)
			return
		}
		apiOK(w, map[string]any{"acked": id})
	case "alert_rules_get":
		rules, err := s.App.AlertRulesList()
		if err != nil {
			apiErr(w, "查询告警规则失败："+err.Error(), 500)
			return
		}
		apiOK(w, map[string]any{"rules": rules})
	case "alert_rules_set":
		if r.Method != http.MethodPost {
			apiErr(w, "仅支持 POST", 405)
			return
		}
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		id, serr := s.App.AlertRuleSave(body)
		if serr != nil {
			apiErr(w, "保存告警规则失败："+serr.Error(), 400)
			return
		}
		apiOK(w, map[string]any{"id": id})
	default:
		apiErr(w, "未知接口: "+route, 404)
	}
}

// alertListParams 解析并钳制告警列表参数：status 空/all=-1，非法也按 -1；limit 1..200 默认 50。
func alertListParams(r *http.Request) (status, limit, offset int) {
	q := r.URL.Query()
	status = -1
	if v := strings.TrimSpace(q.Get("status")); v != "" && !strings.EqualFold(v, "all") {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 2 {
			status = n
		}
	}
	limit = queryInt(r, "limit")
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset = queryInt(r, "offset")
	return status, limit, offset
}
