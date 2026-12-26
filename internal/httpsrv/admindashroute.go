// 管理端仪表盘路由入口。
//
// 从 admincore.go 拆出（原文件超 200 行硬上限）；聚合查询在 admindashboard.go。
package httpsrv

import (
	"net/http"
)

// adminDashboard 仪表盘统计
func (s *Server) adminDashboard(w http.ResponseWriter, r *http.Request) {
	// q1 执行单值查询。
	// 注意：不能按列名取值——无别名的聚合列（如 COALESCE(...)）列名不可预期，
	// 必须取结果行里的第一个值。这就是 today_tokens/avg_ms 曾返回 0 的原因。
	q1 := func(sql string) int {
		rows, err := s.App.DB.Query(sql)
		if err != nil || len(rows) == 0 {
			return 0
		}
		for _, v := range rows[0] {
			return intOfAny(map[string]any{"v": v}, "v")
		}
		return 0
	}

	// 今日日期（站点时区）：汇总表按日存，用参数绑定而不是 CURDATE()，
	// 保证「今日」口径与 a.Now() 的站点时区一致（CURDATE() 取的是 MySQL 会话时区）
	today := s.App.Now().Format("2006-01-02")
	todayParts := s.dashTodayParts(today)
	todayOK, todayFail, todayTok, avgMS := todayParts.OK, todayParts.Fail, todayParts.Total, todayParts.AvgMS

	stats := map[string]any{
		"sources":    q1("SELECT COUNT(*) FROM api_sources"),
		"sources_on": q1("SELECT COUNT(*) FROM api_sources WHERE status = 1"),
		"keys":       q1("SELECT COUNT(*) FROM client_keys"),
		"users":      q1("SELECT COUNT(*) FROM users"),
		// 今日与累计全部读日汇总表：清空明细（logs_purge）不再让这些数字归零。
		// 累计成功数因此成为「只增不减」的运营指标，符合直觉。
		"today_ok":   todayOK,
		"today_fail": todayFail,
		"total_ok":   s.dashTotalOK(),
		// 载荷降级告警：读取真实降级状态（阶段 8 T8.14，不再恒 nil）
		"payload_alert": s.App.PayloadAlertGet(),
	}

	// 总 token（独立累计表 usage_totals：清空日志不影响累计、BIGINT 无上限）
	stats["tokens"] = map[string]any{"total": q1("SELECT CAST(total_tokens AS SIGNED) FROM usage_totals WHERE id = 1")}

	stats["today_tokens"] = todayTok
	// 今日 token 分项（2026-11-24）：供概览卡片展示「总 token / 命中 / 未命中 / 输出」。
	// 口径与 trend 一致，三路互不重叠：hit + uncached = 输入，out 独立。
	stats["today_token_parts"] = map[string]any{
		"total":    todayParts.Total,
		"hit":      todayParts.Hit,
		"uncached": todayParts.Uncached,
		"out":      todayParts.Out,
		"input":    todayParts.Hit + todayParts.Uncached,
	}
	stats["avg_ms"] = avgMS

	// 近 7 天趋势（前端按日期补齐空白天）
	stats["trend"] = s.dashTrend(7)

	// 趋势图悬停明细：按天「用户 × 模型 → token」（2026-11-24 需第5条）
	stats["trend_user_model"] = s.dashTrendUserModel(7, 40)

	// 全站累积 token（2026-11-24 第3条：总 Token 卡片要区分「今日」与「全站累积」）
	//
	// 优先级：usage_totals 是独立累计表（BIGINT 无上限、清空日志不受影响），
	// 是权威来源；若该表还没被初始化（值为 0 或表不存在），退回
	// SUM(usage_daily) 兜底，避免卡片显示一个恒定的 0。
	allTok := q1("SELECT CAST(total_tokens AS SIGNED) FROM usage_totals WHERE id = 1")
	if allTok <= 0 {
		allTok = q1("SELECT COALESCE(SUM(prompt_tokens + completion_tokens),0) FROM usage_daily")
	}
	stats["tokens_all"] = allTok

	// 今日模型 Top 6
	stats["top_models"] = s.dashTopModels(today, 6)

	// 今日各源成功/失败
	stats["sources_today"] = s.dashSourcesToday(today, 20)

	// 今日各用户用量（需求：分散显示每个用户今天用了多少、成功失败多少）
	stats["users_today"] = s.dashUsersToday(today, 20)

	apiOK(w, stats)
}
