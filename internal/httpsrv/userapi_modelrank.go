// 本文件由 userapi.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

// userModelRank 我近 N 天最常用的模型排行（第7条）
// 详细决策记录已移入知识库与提交说明。
func (s *Server) userModelRank(uid, days, limit int) []map[string]any {
	rows, _ := s.App.DB.Query(
		`SELECT model,
		        COALESCE(SUM(n),0) n,
		        COALESCE(SUM(prompt_tokens + completion_tokens),0) tok
		 FROM usage_daily_model
		 WHERE user_id = ? AND model <> ''
		   AND day >= DATE_SUB(CURDATE(), INTERVAL ? DAY)
		 GROUP BY model
		 ORDER BY tok DESC, n DESC LIMIT ?`, uid, days-1, limit)
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"model": strOf(row, "model"),
			"n":     intOfAny(row, "n"),
			"tok":   intOfAny(row, "tok"),
		})
	}
	return out
}

// userRecentCalls 我最近的调用明细（第7条）
// 详细决策记录已移入知识库与提交说明。
func (s *Server) userRecentCalls(uid, limit int) []map[string]any {
	rows, _ := s.App.DB.Query(
		`SELECT r.created_at t, r.model model, r.status st, r.response_ms ms,
		        r.prompt_tokens pt, r.completion_tokens ct, r.cached_tokens cache,
		        COALESCE(s.name,'') src
		 FROM request_logs r
		 JOIN client_keys k ON k.id = r.client_key_id
		 LEFT JOIN api_sources s ON s.id = r.source_id
		 WHERE k.user_id = ?
		 ORDER BY r.id DESC LIMIT ?`, uid, limit)
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		pt := intOfAny(row, "pt")
		ct := intOfAny(row, "ct")
		out = append(out, map[string]any{
			"time":   strOf(row, "t"),
			"model":  strOf(row, "model"),
			"ok":     intOfAny(row, "st") == 1,
			"ms":     intOfAny(row, "ms"),
			"tokens": pt + ct,
			"cached": intOfAny(row, "cache"),
			"source": strOf(row, "src"),
		})
	}
	return out
}
