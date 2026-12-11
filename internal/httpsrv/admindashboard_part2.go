// 本文件由 admindashboard.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import "aiapigo/internal/app"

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
//
// 这是原先没有的视图。user_id=0 是未绑定用户的超级密钥，
// 单列出来显示为「超级密钥」而不是伪装成某个用户。
//
// ## 两个数都要（需求方 2026-12-07）
//
//	tok     = prompt + completion          用户实际发了多少 token
//	billed  = 按跨模型倍率折算后的扣减量   额度真正掉了多少
//
// 为什么不能只给一个：
//
//	只给 tok     调贵模型的用户看起来"用得不多"，实际额度掉得快 → 管理员以为漏扣
//	只给 billed  看不出用户真实请求量，排查"为什么这人额度掉这么快"没有线索
//
// 两者在**全部调用锚模型**时相等（倍率 1/1/1）。当前线上流量 100% 是
// deepseek-flash，所以现在两列数字一样；一旦有人调 deepseek-v4-pro
// 这类贵模型，billed 就会大于 tok，差额正是倍率造成的。
//
// ## 为什么必须读 usage_daily_model 而不是 usage_daily
//
// usage_daily 按「日期 × 用户 × 源」聚合，**没有模型维度**，无法还原倍率。
// usage_daily_model 有模型名，可以对每个模型单独取倍率再累加。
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
//
// 逐模型取倍率再累加，与扣减链路同源（app.CrossModelMultiplier →
// app.PlanTokens）。模型名读不到或倍率取不到时回落 1/1/1，
// 与扣减侧的行为一致（宁可 1:1，不猜一个倍率）。
//
// 缓存命中**不打折**（2026-12-07 定稿）：额度 = 输入 + 输出，
// 所以这里直接用 prompt + completion，不再有"未命中 + 输出 + 缓存/10"。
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
