// 本文件由 admindashboard.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

// dashTrendUserModel 趋势图悬停明细：按天列出「用户 × 模型 → token」
//
// 需求（2026-11-24）：管理端趋势图悬停时，要能看到「每个用户调用的哪个模型
// 产生了多少总 token」。这是 usage_daily（日期×用户×源）无法回答的——
// 维度不同，只有 usage_daily_model 才有「用户×模型」的组合。
//
// 返回按天分组的嵌套结构：
//
//	{ "2026-11-24": [ {user:"alice", model:"gpt-4o", tok:1234, n:5, hit:100}, ... ] }
//
// 每用户每天最多取 limit 个模型（按 token 降序），避免单个重度用户
// 把某天的数组撑到几百条——悬停提示卡也放不下。被截断的部分对总量无影响
// （曲线本身仍来自 usage_daily，这里是纯补充信息）。
//
// user_id=0 是未绑定用户的超级密钥，显示为「超级密钥」而不是空白。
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
		`SELECT COALESCE(s.name,'') name, COALESCE(SUM(u.ok_n),0) ok_n,
		        COALESCE(SUM(u.fail_n),0) fail_n, u.source_id sid
		 FROM usage_daily u LEFT JOIN api_sources s ON s.id = u.source_id
		 WHERE u.day = ?
		 GROUP BY u.source_id, s.name
		 ORDER BY ok_n DESC, sid ASC LIMIT ?`, day, limit)
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		name := strOf(row, "name")
		if name == "" {
			name = "未记录源"
		}
		out = append(out, map[string]any{
			"name":   name,
			"ok_n":   intOfAny(row, "ok_n"),
			"fail_n": intOfAny(row, "fail_n"),
		})
	}
	return out
}

// dashUsersToday 今日各用户用量排行（需求：分散显示每个用户用了多少）
//
// 这是原先没有的视图。user_id=0 是未绑定用户的超级密钥，
// 单列出来显示为「超级密钥」而不是伪装成某个用户。
func (s *Server) dashUsersToday(day string, limit int) []map[string]any {
	// tok 就是**额度口径**（2026-12-07 定稿）。
	//
	// 曾经这里同时给「计费 token」（未命中 + 输出 + 缓存/10）与「原始 token」
	// （prompt + completion）两个数，因为额度按前者扣、看板显示后者，差 5-6 倍，
	// 于是出现「免费用户每天 1000 万额度，怎么用了 2000 多万」的假象。
	//
	// 现在额度就是 token 总数（缓存命中不打折，见 app/billing_tokens.go 的
	// tokenPlanCacheDivisor），两个口径合一：这个数可以直接与额度包比。
	// 仍要注意它是**日汇总表**按「日期×用户×源」聚合的，不带模型维度，
	// 所以跨模型倍率无法在这里还原；权威的扣减量仍是额度包的 token_used。
	rows, _ := s.App.DB.Query(
		`SELECT u.user_id uid, COALESCE(us.username,'') username,
		        COALESCE(SUM(u.ok_n),0) ok_n, COALESCE(SUM(u.fail_n),0) fail_n,
		        COALESCE(SUM(u.prompt_tokens + u.completion_tokens),0) tok
		 FROM usage_daily u LEFT JOIN users us ON us.id = u.user_id
		 WHERE u.day = ?
		 GROUP BY u.user_id, us.username
		 ORDER BY (ok_n + fail_n) DESC, uid ASC LIMIT ?`, day, limit)
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		name := strOf(row, "username")
		if name == "" {
			name = "超级密钥"
		}
		out = append(out, map[string]any{
			"uid":      intOfAny(row, "uid"),
			"username": name,
			"ok_n":     intOfAny(row, "ok_n"),
			"fail_n":   intOfAny(row, "fail_n"),
			"tok":      intOfAny(row, "tok"),
		})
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
