// 管理端「资金审计账本」查询（route=audit_logs，2026-11-27 新增）
//
// 与 route=balance_logs 的区别：
//   balance_logs 是逐笔流水（含模型调用消费），量大且会被定期清理；
//   本接口查的是 balance_audit_logs——只含资金事件、永不清理。
//
// 典型用途（管理员排查）：
//   「这个用户的钱是哪来的」→ 按 user_id 查，看入账事件
//   「这笔 20 元兑换什么时候发生」→ 按卡密号搜 ref_id
//   「今天全站有哪些资金动作」→ 不传 user_id，按时间倒序
//
// 入参（query string）：
//
//	uid    可选，限定用户
//	type   可选，事件类型（checkin/redeem/adjust/convert/grant_expire）
//	q      可选，关键词（匹配 remark / ref_id / operator）
//	page   可选，从 1 开始
//
// 出参 {logs, total, page, pages, limit}
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

// auditLogsPerPage 账本分页大小（比流水页大：账本行少，一屏多看几条更实用）
const auditLogsPerPage = 50

// adminAuditLogs 资金审计账本列表
func (s *Server) adminAuditLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	// 动态条件一律参数化拼接，绝不把用户输入拼进 SQL
	whereSQL := "1=1"
	args := []any{}

	if uid := queryUserID(r); uid > 0 {
		whereSQL += " AND a.user_id = ?"
		args = append(args, uid)
	}
	if typ := strings.TrimSpace(q.Get("type")); typ != "" {
		// 白名单：只接受已知事件类型，未知值直接忽略（不报错，避免筛选器
		// 存了个旧类型就整页空白）
		switch typ {
		case "checkin", "redeem", "adjust", "convert", "grant_expire":
			whereSQL += " AND a.type = ?"
			args = append(args, typ)
		}
	}
	if kw := strings.TrimSpace(q.Get("q")); kw != "" {
		if len(kw) > 64 {
			kw = kw[:64]
		}
		like := "%" + kw + "%"
		whereSQL += " AND (a.remark LIKE ? OR a.ref_id LIKE ? OR a.operator LIKE ?)"
		args = append(args, like, like, like)
	}

	page := app.MaxInt(1, app.AtoiSafe(q.Get("page")))
	limit := auditLogsPerPage

	total := 0
	if row, err := s.App.DB.QueryRow(
		"SELECT COUNT(*) c FROM balance_audit_logs a WHERE "+whereSQL, args...); err == nil {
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
	rows, _ := s.App.DB.Query(
		`SELECT a.id, a.user_id, a.type, a.amount,
		        a.balance_before, a.granted_before, a.topup_before,
		        a.balance_after, a.granted_after, a.topup_after,
		        a.expire_at, a.remark, a.operator, a.ref_type, a.ref_id,
		        a.balance_log_id, a.created_at, u.username
		 FROM balance_audit_logs a LEFT JOIN users u ON u.id = a.user_id
		 WHERE `+whereSQL+` ORDER BY a.id DESC LIMIT ? OFFSET ?`, listArgs...)

	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		// 金额类一律 moneyOf：decimal 列以字符串返回，floatOfAny 会把负号吃掉
		list = append(list, map[string]any{
			"id":             appInt(row, "id"),
			"user_id":        appInt(row, "user_id"),
			"username":       strOf(row, "username"),
			"type":           strOf(row, "type"),
			"amount":         moneyOf(row["amount"]),
			"balance_before": moneyOf(row["balance_before"]),
			"granted_before": moneyOf(row["granted_before"]),
			"topup_before":   moneyOf(row["topup_before"]),
			"balance_after":  moneyOf(row["balance_after"]),
			"granted_after":  moneyOf(row["granted_after"]),
			"topup_after":    moneyOf(row["topup_after"]),
			"expire_at":      nullableStrValue(row, "expire_at"),
			"remark":         strOf(row, "remark"),
			"operator":       strOf(row, "operator"),
			"ref_type":       strOf(row, "ref_type"),
			"ref_id":         strOf(row, "ref_id"),
			"balance_log_id": app.IntPtrOf(row, "balance_log_id"),
			"created_at":     strOf(row, "created_at"),
		})
	}
	apiOK(w, map[string]any{
		"logs": list, "total": total, "page": page, "pages": pages, "limit": limit,
	})
}
