// 阶段 8 T8.18：运营仪表盘多维筛选（时间范围/用户/模型/供应商/账号）。
// 只读聚合；p95 由 metrics_minute 直方图估算，明细回退 request_logs。
package app

import (
	"math"
	"time"
)

// DashboardMetrics 返回总览 + 按模型/源/账号/协议的聚合（供 dashboard_metrics 多维筛选）。
// 空数据返回零值结构与空数组，不报错。
func (a *App) DashboardMetrics(f DiagnoseFilter) (map[string]any, error) {
	base := map[string]any{
		"from": time.Time{}, "to": time.Time{},
		"summary": map[string]any{}, "by_model": []map[string]any{},
		"by_source": []map[string]any{}, "by_account": []map[string]any{},
		"by_protocol": []map[string]any{},
	}
	if a == nil || a.DB == nil {
		return base, nil
	}
	f = f.Normalize(a.Now())
	where, args := diagnoseWhere(f, "")
	where += " AND status <> 2"

	summary := map[string]any{
		"total": 0, "ok": 0, "fail": 0, "success_rate": 0.0,
		"avg_ms": 0.0, "avg_ttft_ms": 0.0, "p95_ms": 0.0,
		"prompt_tokens": 0, "completion_tokens": 0, "cached_tokens": 0, "cost": 0.0,
	}
	rows, err := a.DB.Query(
		"SELECT COUNT(*) AS total, "+
			"SUM(CASE WHEN status = 1 THEN 1 ELSE 0 END) AS ok, "+
			"SUM(CASE WHEN status = 0 THEN 1 ELSE 0 END) AS fail, "+
			"COALESCE(SUM(CASE WHEN response_ms > 0 THEN response_ms ELSE 0 END),0) AS lat_sum, "+
			"SUM(CASE WHEN response_ms > 0 THEN 1 ELSE 0 END) AS lat_n, "+
			"COALESCE(SUM(CASE WHEN ttft_ms > 0 THEN ttft_ms ELSE 0 END),0) AS ttft_sum, "+
			"SUM(CASE WHEN ttft_ms > 0 THEN 1 ELSE 0 END) AS ttft_n, "+
			"COALESCE(SUM(prompt_tokens),0) AS pt, COALESCE(SUM(completion_tokens),0) AS ct, "+
			"COALESCE(SUM(cached_tokens),0) AS cache, COALESCE(SUM(cost),0) AS cost "+
			"FROM request_logs WHERE "+where, args...)
	if err == nil && len(rows) > 0 {
		sum := rows[0]
		total := alertIntOf(sum, "total", 0)
		ok := alertIntOf(sum, "ok", 0)
		latN := alertIntOf(sum, "lat_n", 0)
		ttftN := alertIntOf(sum, "ttft_n", 0)
		rate, avg, ttft := 0.0, 0.0, 0.0
		if total > 0 {
			rate = math.Round(float64(ok)/float64(total)*10000) / 100
		}
		if latN > 0 {
			avg = math.Round(float64(alertIntOf(sum, "lat_sum", 0))/float64(latN)*100) / 100
		}
		if ttftN > 0 {
			ttft = math.Round(float64(alertIntOf(sum, "ttft_sum", 0))/float64(ttftN)*100) / 100
		}
		summary = map[string]any{
			"total": total, "ok": ok, "fail": alertIntOf(sum, "fail", 0), "success_rate": rate,
			"avg_ms": avg, "avg_ttft_ms": ttft, "p95_ms": a.dashboardP95(f),
			"prompt_tokens": alertIntOf(sum, "pt", 0), "completion_tokens": alertIntOf(sum, "ct", 0),
			"cached_tokens": alertIntOf(sum, "cache", 0),
			"cost":          math.Round(alertFloatOf(sum, "cost", 0)*1e6) / 1e6,
		}
	}

	group := func(sel string) []map[string]any {
		qargs := append(append([]any{}, args...), f.Limit)
		rs, qerr := a.DB.Query(
			"SELECT "+sel+" AS k, COUNT(*) AS total, "+
				"SUM(CASE WHEN status = 1 THEN 1 ELSE 0 END) AS ok, "+
				"COALESCE(SUM(prompt_tokens),0) AS pt, COALESCE(SUM(completion_tokens),0) AS ct, "+
				"COALESCE(SUM(cost),0) AS cost, "+
				"AVG(CASE WHEN response_ms > 0 THEN response_ms ELSE NULL END) AS avg_ms "+
				"FROM request_logs WHERE "+where+" GROUP BY k ORDER BY total DESC LIMIT ?", qargs...)
		if qerr != nil {
			return []map[string]any{}
		}
		out := make([]map[string]any, 0, len(rs))
		for _, m := range rs {
			total := alertIntOf(m, "total", 0)
			ok := alertIntOf(m, "ok", 0)
			rate := 0.0
			if total > 0 {
				rate = math.Round(float64(ok)/float64(total)*10000) / 100
			}
			out = append(out, map[string]any{
				"key": alertStrOf(m, "k"), "total": total, "ok": ok, "fail": total - ok,
				"success_rate": rate, "avg_ms": math.Round(alertFloatOf(m, "avg_ms", 0)*100) / 100,
				"prompt_tokens": alertIntOf(m, "pt", 0), "completion_tokens": alertIntOf(m, "ct", 0),
				"cost": math.Round(alertFloatOf(m, "cost", 0)*1e6) / 1e6,
			})
		}
		return out
	}

	protoSel := "COALESCE(NULLIF(protocol, ''), protocol_in, '')"
	if !a.columnExists("request_logs", "protocol") {
		protoSel = "COALESCE(protocol_in, '')"
	}
	return map[string]any{
		"from": f.From, "to": f.To, "summary": summary,
		"by_model":    group("COALESCE(model, '')"),
		"by_source":   group("CAST(COALESCE(source_id, 0) AS CHAR)"),
		"by_account":  group("CAST(COALESCE(source_key_id, 0) AS CHAR)"),
		"by_protocol": group(protoSel),
	}, nil
}

// dashboardP95 用 metrics_minute 的直方图估算 P95；指标表无数据返回 0。
func (a *App) dashboardP95(f DiagnoseFilter) float64 {
	where, args := diagnoseWhere(f, "")
	rows, err := a.DB.Query("SELECT histogram FROM metrics_minute WHERE "+where, args...)
	if err != nil || len(rows) == 0 {
		return 0
	}
	var hist Histogram
	for _, m := range rows {
		if hs := alertStrOf(m, "histogram"); hs != "" {
			hist.Merge(UnmarshalHistogram(hs))
		}
	}
	if hist.Total() <= 0 {
		return 0
	}
	return math.Round(Percentile(hist, 95)*100) / 100
}
