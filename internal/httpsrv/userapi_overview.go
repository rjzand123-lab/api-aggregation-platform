// 用户概览页的「近 7 天用量」分支（2026-12-11 从 userapi_part3.go 拆出）。
//
// 拆分依据是行数死线：userProfile 同时装「今日汇总」与「近 7 天趋势」两段，
// 加上登录来源字段后越过 240 行。两段的取数源也不同（今日读 usage_daily
// 当日聚合，趋势读 usage_daily 逐日 + balance_logs 逐日），拆开反而更好读。
//
// 口径不变，与拆分前逐字一致：明细被清理后曲线仍完整（读汇总表），
// 消费只认 balance_logs（计费流水的权威来源）。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// userOverview 近 7 天用量趋势 + 模型排行 + 最近调用
func (s *Server) userOverview(w http.ResponseWriter, uid int) {
	// 近 7 天用量：读日汇总表（usage_daily），不再聚合 request_logs 明细。
	//
	// 为什么必须换源：明细被管理员清理后，用户这边近 7 天曲线会整片空白，
	// 而「我用过多少」属于用户侧的历史事实，不该因为后台清日志而消失。
	// 汇总表按 (day, user_id, source_id) 存，这里按 user_id 过滤后按天求和，
	// 因此仍然**只包含该用户自己**的数据（水平隔离由 SQL 条件保证）。
	rows, _ := s.App.DB.Query(
		`SELECT day d, COALESCE(SUM(ok_n),0) req,
		        COALESCE(SUM(prompt_tokens + completion_tokens),0) tok,
		        COALESCE(SUM(cached_tokens),0) cached,
		        COALESCE(SUM(prompt_tokens),0) prompt
		 FROM usage_daily
		 WHERE user_id = ? AND day >= DATE_SUB(CURDATE(), INTERVAL 6 DAY)
		 GROUP BY day ORDER BY d ASC`, uid)
	useByDay := map[string]map[string]any{}
	for _, row := range rows {
		useByDay[strOf(row, "d")] = row
	}
	// 消费仍读 balance_logs：它是计费流水的权威来源，本来就不随日志清理删除，
	// 且金额只有这一份，不另存副本以免与账目对不上。
	costRows, _ := s.App.DB.Query(
		`SELECT DATE(created_at) d, COALESCE(SUM(-amount),0) cost FROM balance_logs
		 WHERE user_id = ? AND type = 'consume' AND created_at >= DATE_SUB(CURDATE(), INTERVAL 6 DAY)
		 GROUP BY DATE(created_at)`, uid)
	costByDay := map[string]float64{}
	for _, row := range costRows {
		// 金额必须用 moneyOf（strconv.ParseFloat）而不是 floatOfAny：
		// floatOfAny 遇 '-' 直接跳过符号，把负数读成正数。
		// 当前 SQL 写的是 SUM(-amount)（已是正数）所以暂未出错，
		// 但只要有人把表达式改成 SUM(amount)，扣费就会变成「收入」。
		costByDay[strOf(row, "d")] = moneyOf(row["cost"])
	}
	// 近 7 天（含今天）逐日填充，缺失日补零
	now := s.App.Now()
	days := make([]map[string]any, 0, 7)
	for i := 6; i >= 0; i-- {
		d := now.AddDate(0, 0, -i).Format("2006-01-02")
		u := useByDay[d]
		days = append(days, map[string]any{
			"date":     d,
			"requests": intOfAny(u, "req"),
			"tokens":   intOfAny(u, "tok"),
			"cached":   intOfAny(u, "cached"),
			"prompt":   intOfAny(u, "prompt"),
			// 输入·未命中 = 输入 - 命中（下限 0，防脏数据为负）。
			// 前端图表按「命中/未命中/输出」三条线画，与后台看板口径一致。
			"uncached":   app.MaxInt(0, intOfAny(u, "prompt")-intOfAny(u, "cached")),
			"completion": intOfAny(u, "tok") - intOfAny(u, "prompt"),
			"cost":       costByDay[d],
		})
	}
	apiOK(w, map[string]any{
		"days":       days,
		"model_rank": s.userModelRank(uid, 7, 6),
		"recent":     s.userRecentCalls(uid, 8),
	})
}
