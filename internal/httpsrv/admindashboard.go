// 管理端仪表盘的数据聚合：全部改读日汇总表（usage_daily / usage_daily_model），
// 详细决策记录已移入知识库与提交说明。
package httpsrv

import (
	"aiapigo/internal/app"
)

// dashTodayParts 今日 token 分项（2026-11-24 新增）
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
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

// ---- 合并自 admindashboard_part2.go ----

// 本文件由 admindashboard.go 按职责拆分而来（原文件超 200 行硬上限）。

// dashTrendUserModel 趋势图悬停明细：按天列出「用户 × 模型 → token」
// 详细决策记录已移入知识库与提交说明。
func (s *Server) dashTrendUserModel(days, limit int) map[string][]map[string]any {
	rows, _ := s.App.DB.Query(
		`SELECT m.day d, m.user_id uid, COALESCE(us.username,'') username,
		        m.model model,
		        COALESCE(m.n,0) n,
		        COALESCE(m.prompt_tokens,0) + COALESCE(m.completion_tokens,0) tok,
		        COALESCE(m.cached_tokens,0) hit
		 FROM usage_daily_model m LEFT JOIN users us ON us.id = m.user_id
		 WHERE m.day >= DATE_SUB(CURDATE(), INTERVAL ? DAY)
		   AND m.model <> ''
		   AND (m.prompt_tokens > 0 OR m.completion_tokens > 0 OR m.n > 0)
		 ORDER BY m.day ASC, tok DESC`, days-1)
	out := map[string][]map[string]any{}
	for _, row := range rows {
		day := strOf(row, "d")
		// 每天最多 limit 条：超出直接跳过（已按 token 降序，保留的是大头）
		if len(out[day]) >= limit {
			continue
		}
		name := strOf(row, "username")
		if name == "" {
			name = "超级密钥"
		}
		out[day] = append(out[day], map[string]any{
			"uid":   intOfAny(row, "uid"),
			"user":  name,
			"model": strOf(row, "model"),
			"n":     intOfAny(row, "n"),
			"tok":   intOfAny(row, "tok"),
			"hit":   intOfAny(row, "hit"),
		})
	}
	return out
}

// dashSourcesToday 今日各源成功/失败（按源聚合）
//
// source_id=0 表示「未命中任何源」（如鉴权失败、上游全挂前就失败），
// 这类行仍然保留并显示为「未记录源」——直接丢弃会让今日总数与
// 成功+失败对不上，管理员会以为统计漏了数据。
func (s *Server) dashSourcesToday(day string, limit int) []map[string]any {
	rows, _ := s.App.DB.Query(
		`SELECT COALESCE(s.name,'') name, COALESCE(s.protocol,'') protocol,
		        COALESCE(SUM(u.ok_n),0) ok_n,
		        COALESCE(SUM(u.fail_n),0) fail_n, u.source_id sid,
		        COALESCE(SUM(u.prompt_tokens),0) prompt,
		        COALESCE(SUM(u.cached_tokens),0) cached
		 FROM usage_daily u LEFT JOIN api_sources s ON s.id = u.source_id
		 WHERE u.day = ?
		 GROUP BY u.source_id, s.name, s.protocol
		 ORDER BY ok_n DESC, sid ASC LIMIT ?`, day, limit)
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		name := strOf(row, "name")
		if name == "" {
			name = "未记录源"
		}
		prompt := intOfAny(row, "prompt")
		cached := intOfAny(row, "cached")
		hitRate := 0.0
		if prompt > 0 {
			hitRate = app.RoundTo(float64(cached)/float64(prompt)*100, 1)
		}
		out = append(out, map[string]any{
			"name":   name,
			"ok_n":   intOfAny(row, "ok_n"),
			"fail_n": intOfAny(row, "fail_n"),
			// 命中率只用于展示：cached 可能为 0 是因为协议不上报，
			// cache_state=unreported/unknown 时前端必须显示「未提供/未知」而不是 0%。
			"prompt":      prompt,
			"cached":      cached,
			"hit_rate":    hitRate,
			"cache_state": cacheStateOf(strOf(row, "protocol")),
		})
	}
	return out
}

// dashUsersToday 今日各用户用量排行（需求：分散显示每个用户用了多少）
// 详细决策记录已移入知识库与提交说明。
func (s *Server) dashUsersToday(day string, limit int) []map[string]any {
	// 计数与原始 token 来自 usage_daily（全量，含未记模型的行）；
	// billed 来自 usage_daily_model 逐模型折算。两者独立累加后合并，
	// 不用 JOIN：一次请求可能跨多个源，JOIN 会放大计数。
	rows, _ := s.App.DB.Query(
		`SELECT u.user_id uid, COALESCE(us.username,'') username,
		        COALESCE(SUM(u.ok_n),0) ok_n, COALESCE(SUM(u.fail_n),0) fail_n,
		        COALESCE(SUM(u.prompt_tokens + u.completion_tokens),0) tok
		 FROM usage_daily u LEFT JOIN users us ON us.id = u.user_id
		 WHERE u.day = ?
		 GROUP BY u.user_id, us.username
		 ORDER BY (ok_n + fail_n) DESC, uid ASC LIMIT ?`, day, limit)
	billed := s.dashBilledByUser(day)
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		name := strOf(row, "username")
		if name == "" {
			name = "超级密钥"
		}
		uid := intOfAny(row, "uid")
		out = append(out, map[string]any{
			"uid":      uid,
			"username": name,
			"ok_n":     intOfAny(row, "ok_n"),
			"fail_n":   intOfAny(row, "fail_n"),
			"tok":      intOfAny(row, "tok"),
			"billed":   billed[uid],
		})
	}
	return out
}

// dashBilledByUser 当日各用户的**实际扣减量**（含跨模型倍率）
// 详细决策记录已移入知识库与提交说明。
func (s *Server) dashBilledByUser(day string) map[int]int {
	rows, _ := s.App.DB.Query(
		`SELECT user_id uid, model,
		        COALESCE(SUM(prompt_tokens),0) p,
		        COALESCE(SUM(cached_tokens),0) hit,
		        COALESCE(SUM(completion_tokens),0) c
		 FROM usage_daily_model
		 WHERE day = ?
		 GROUP BY user_id, model`, day)
	out := map[int]int{}
	for _, row := range rows {
		uid := intOfAny(row, "uid")
		p := int64(intOfAny(row, "p"))
		hit := int64(intOfAny(row, "hit"))
		c := int64(intOfAny(row, "c"))
		if p <= 0 && c <= 0 {
			continue
		}
		// 与 app.SplitUsage 同口径：未命中 = prompt - cached，钳 0；
		// cached > prompt 时不把命中钳到 prompt（Anthropic 形状的源如此）。
		miss := p - hit
		if miss < 0 {
			miss = 0
		}
		hm, mm, om := app.CrossModelMultiplier(s.App, 0, strOf(row, "model"))
		out[uid] += int(float64(hit)*hm) + int(float64(miss)*mm) + int(float64(c)*om)
	}
	return out
}

// dashTotalOK 历史累计成功数（不受明细清理影响）
//
// 原先读 COUNT(*) FROM request_logs：清空日志后「累计成功」直接归零，
// 而累计数本该是只增不减的运营指标。
func (s *Server) dashTotalOK() int {
	rows, _ := s.App.DB.Query("SELECT COALESCE(SUM(ok_n),0) n FROM usage_daily")
	if len(rows) > 0 {
		return intOfAny(rows[0], "n")
	}
	return 0
}
