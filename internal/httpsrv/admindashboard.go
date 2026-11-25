// 管理端仪表盘的数据聚合：全部改读日汇总表（usage_daily / usage_daily_model），
// 而不是直接聚合 request_logs 明细。
//
// 为什么必须换源：所有图表原先直接聚合 request_logs。一旦管理员清理日志
// （logs_purge），近 7 天曲线、今日成功/失败、各源排行立刻全部变成空白——
// 历史统计被「删明细」连带抹掉。汇总表与明细同源产生、独立留存，
// 因此清理明细只影响可追溯的逐条记录，不影响任何统计视图。
//
// 代价（明确接受）：汇总由 Redis 分钟桶每分钟刷一次，因此**今日**的数字
// 最多滞后一分钟。这是「高频写入不直接打库」的必然取舍，用户已确认。
//
// 契约：输出字段名与原实现逐字一致（前端 admin-dashboard.js 直接读），
// 新增字段只增不改，避免后台页面静默失效。
package httpsrv

// dashTodayTotals 今日汇总（成功/失败/token/平均耗时）
//
// 只取「今天的行」，由 usage_daily 按 user_id/source_id 分组求和——
// 单用户单源一行，一天最多「用户数 × 源数」行，比扫明细快几个量级。
func (s *Server) dashTodayTotals(day string) (ok, fail, tok, avgMS int) {
	t := s.dashTodayParts(day)
	return t.OK, t.Fail, t.Total, t.AvgMS
}

// dashTodayParts 今日 token 分项（2026-11-24 新增）
//
// 为什么要单开一个结构而不是继续加返回值：今日卡片要展示「总 token」，
// 而命中率卡片要展示「命中 / 未命中 / 输出」三路明细。返回 4 个 int 的
// 旧签名已经到极限，再塞就要变成 7 个返回值，调用方极易错位。
//
// 口径与 dashTrend 完全一致（三路互不重叠，相加等于 Total）：
//
//	Hit      = cached_tokens
//	Uncached = prompt_tokens - cached_tokens（下限 0，防脏数据为负）
//	Out      = completion_tokens
//	Total    = prompt_tokens + completion_tokens（= Hit + Uncached + Out）
type dashTodayTokens struct {
	OK       int
	Fail     int
	AvgMS    int
	Hit      int
	Uncached int
	Out      int
	Total    int
}

// dashTodayParts 一次查询取出今日全部 token 分项
func (s *Server) dashTodayParts(day string) dashTodayTokens {
	var t dashTodayTokens
	rows, _ := s.App.DB.Query(
		`SELECT COALESCE(SUM(ok_n),0) ok_n, COALESCE(SUM(fail_n),0) fail_n,
		        COALESCE(SUM(prompt_tokens + completion_tokens),0) tok,
		        COALESCE(SUM(cached_tokens),0) hit,
		        COALESCE(SUM(GREATEST(prompt_tokens - cached_tokens, 0)),0) uncached,
		        COALESCE(SUM(completion_tokens),0) out_n,
		        COALESCE(SUM(ms_sum),0) ms_sum, COALESCE(SUM(ms_n),0) ms_n
		 FROM usage_daily WHERE day = ?`, day)
	if len(rows) == 0 {
		return t
	}
	r := rows[0]
	t.OK, t.Fail = intOfAny(r, "ok_n"), intOfAny(r, "fail_n")
	t.Total = intOfAny(r, "tok")
	t.Hit = intOfAny(r, "hit")
	t.Uncached = intOfAny(r, "uncached")
	t.Out = intOfAny(r, "out_n")
	// 平均耗时 = 耗时合计 / 计入请求数（与旧 AVG(response_ms) 口径一致：
	// 只统计 response_ms>0 的成功请求，分母为 0 时返回 0 而不是 NaN）
	if msN := intOfAny(r, "ms_n"); msN > 0 {
		// 四舍五入到整毫秒：+msN/2 再整除，避免引入浮点与额外依赖
		t.AvgMS = (intOfAny(r, "ms_sum") + msN/2) / msN
	}
	return t
}

// dashTrend 近 N 天趋势（按天求和）
//
// 返回的 d 为 "YYYY-MM-DD"。缺失日期**不补**（前端已有补齐逻辑，
// 且补零属于展示层职责），但这里保证只返回有行的日期。
func (s *Server) dashTrend(days int) []map[string]any {
	// 分项返回输入命中 / 输入未命中 / 输出三路 token（2026-11-24）。
	//
	// **当前前端已不读这三项**：趋势图改为「一条总 Token 线 + 悬停展示
	// 用户×模型明细」，拆线会互相压盖反而看不清。但这里仍然返回——
	// 接口契约只增不改，删字段会让任何还在读旧版的客户端静默拿到
	// undefined（历史上已因字段名不一致踩过一次坑）。若确认永久不需要，
	// 应作为一次明确的契约变更单独处理，而不是顺手删。
	//
	// 口径（三路互不重叠，相加等于总量）：
	//   命中   = cached_tokens
	//   未命中 = prompt_tokens - cached_tokens（下限 0，防脏数据为负）
	//   输出   = completion_tokens
	rows, _ := s.App.DB.Query(
		`SELECT day d,
		        COALESCE(SUM(ok_n),0) ok,
		        COALESCE(SUM(fail_n),0) fail,
		        COALESCE(SUM(prompt_tokens + completion_tokens),0) tok,
		        COALESCE(SUM(cached_tokens),0) cached,
		        COALESCE(SUM(GREATEST(prompt_tokens - cached_tokens, 0)),0) uncached,
		        COALESCE(SUM(completion_tokens),0) AS out_n
		 FROM usage_daily
		 WHERE day >= DATE_SUB(CURDATE(), INTERVAL ? DAY)
		 GROUP BY day ORDER BY day ASC`, days-1)
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"d":    strOf(row, "d"),
			"ok":   intOfAny(row, "ok"),
			"fail": intOfAny(row, "fail"),
			"tok":  intOfAny(row, "tok"),
			// 分项（前端折线图用这三条线替换单一总量线）
			"cached":   intOfAny(row, "cached"),
			"uncached": intOfAny(row, "uncached"),
			"out":      intOfAny(row, "out_n"),
		})
	}
	return out
}

// dashTopModels 今日模型 Top N（按成功请求数）
func (s *Server) dashTopModels(day string, limit int) []map[string]any {
	rows, _ := s.App.DB.Query(
		`SELECT model, COALESCE(SUM(n),0) n FROM usage_daily_model
		 WHERE day = ? AND model <> ''
		 GROUP BY model ORDER BY n DESC LIMIT ?`, day, limit)
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"model": strOf(row, "model"),
			"n":     intOfAny(row, "n"),
		})
	}
	return out
}
