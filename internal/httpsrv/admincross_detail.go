// 异常交叉分析 · 线索①的下钻（2026-12-11）。
//
// 从 admincross.go 拆出（同文件行数原因）。职责单一：给定一个密钥，
// 列出它在窗口内从哪些网段调用过、各多少次、首末时间与具体 IP。
//
// 为什么要下钻：总览只给「5 个网段」这个数字，管理员无法据此判断
// 是转卖还是自己出差。看到具体是 5 个不同省份的机房段，还是同城
// 5 个小区段，处置方式完全不同。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// adminCrossKeyDetail 线索①的下钻：某个密钥具体从哪些网段、什么时间调用
func (s *Server) adminCrossKeyDetail(w http.ResponseWriter, r *http.Request) {
	keyID := app.AtoiSafe(r.URL.Query().Get("key_id"))
	if keyID <= 0 {
		apiErr(w, "缺少密钥 ID", 400)
		return
	}
	hours := clampHours(app.AtoiSafe(r.URL.Query().Get("hours")))
	rows, err := s.App.DB.Query(
		`SELECT `+crossSegExpr("client_ip")+` AS seg, COUNT(*) AS n,
		        MIN(created_at) AS first_at, MAX(created_at) AS last_at,
		        GROUP_CONCAT(DISTINCT client_ip ORDER BY client_ip SEPARATOR ', ') AS ips
		   FROM request_logs
		  WHERE client_key_id = ? AND created_at >= DATE_SUB(NOW(), INTERVAL ? HOUR)
		    AND client_ip <> ''
		  GROUP BY seg
		  ORDER BY n DESC`, keyID, hours)
	if err != nil {
		apiErr(w, "查询失败", 500)
		return
	}
	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, map[string]any{
			"segment":  strOf(row, "seg"),
			"calls":    intOfAny(row, "n"),
			"first_at": strOf(row, "first_at"),
			"last_at":  strOf(row, "last_at"),
			"ips":      app.TruncRunesEllipsis(strOf(row, "ips"), 300),
		})
	}
	apiOK(w, map[string]any{"hours": hours, "segments": list})
}
