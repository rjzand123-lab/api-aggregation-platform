// 本文件由 userapi.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

// userModelRank 我近 N 天最常用的模型排行（第7条）
//
// 读 usage_daily_model（日期×用户×模型），按 token 降序取前 limit 个。
// 为什么按 token 而不是次数排：用户关心「哪个模型最费」，次数多但都是
// 短请求的模型并不消耗额度，按次数排会得到误导性结论。
// 返回里同时带次数，前端可一并展示。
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
//
// 读 request_logs 取最近 limit 条。这里**必须**限定 user_id——
// 明细表是全站共用的，忘记加条件就是把所有人的调用记录泄露给任意用户。
// 关联 client_keys 取得 user_id，并对密钥授权范围不做任何放宽。
//
// 注意：明细会被管理员清理（logs_purge），因此这只是「最近记录」，
// 历史统计以 usage_daily 为准，两者语义不同，不能互相替代。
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
