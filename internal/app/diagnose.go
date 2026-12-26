// 阶段 8 T8.9/T8.10/T8.12/T8.13：错误诊断、Token 差异与多维统计（只读聚合，不改账务）。
package app

import (
	"math"
	"strings"
	"time"
)

// DiagnoseFilter 诊断/统计接口的统一筛选条件（各字段零值表示不限）。
type DiagnoseFilter struct {
	From      time.Time
	To        time.Time
	Hours     int
	Model     string
	SourceID  int
	AccountID int
	UserID    int
	Limit     int
}

// Normalize 填充默认值并钳制：Hours 1..720 默认 24，Limit 1..200 默认 50，
// From/To 均零值取最近 Hours 小时；只给 To 则 From=To-Hours；只给 From 则 To=now。
func (f DiagnoseFilter) Normalize(now time.Time) DiagnoseFilter {
	if f.Hours == 0 {
		f.Hours = 24
	} else if f.Hours < 1 {
		f.Hours = 1
	} else if f.Hours > 720 {
		f.Hours = 720
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}
	if f.From.IsZero() && f.To.IsZero() {
		f.To = now
		f.From = now.Add(-time.Duration(f.Hours) * time.Hour)
	} else if f.From.IsZero() {
		f.From = f.To.Add(-time.Duration(f.Hours) * time.Hour)
	} else if f.To.IsZero() {
		f.To = now
	}
	if f.To.Before(f.From) {
		f.From, f.To = f.To, f.From
	}
	f.Model = strings.TrimSpace(f.Model)
	return f
}

// ErrorClassBucket 把 error_reason / upstream_status 归到固定错误桶（未知归 unknown）。
func ErrorClassBucket(errorReason string, upstreamStatus int) string {
	switch strings.TrimSpace(errorReason) {
	case ErrReasonUpstreamTimeout:
		return "upstream_timeout"
	case ErrReasonUpstreamRateLimit:
		return "upstream_rate_limit"
	case ErrReasonUpstreamAuth:
		return "upstream_auth"
	case ErrReasonUpstreamModelMissing:
		return "upstream_model_not_found"
	case ErrReasonClientCancel:
		return "client_cancel"
	case ErrReasonLocalBlock:
		return "local_block"
	case ErrReasonUpstreamError, ErrReasonEmpty:
		return "upstream_error"
	case ErrReasonNoSource:
		return "no_source"
	}
	switch {
	case upstreamStatus == 429:
		return "upstream_rate_limit"
	case upstreamStatus == 401 || upstreamStatus == 403:
		return "upstream_auth"
	case upstreamStatus == 404:
		return "upstream_model_not_found"
	case upstreamStatus >= 400:
		return "upstream_error"
	}
	return "unknown"
}

// ComputeTokenDiff 对比上游 usage 与平台统计：返回差异百分比与是否超阈值。
// 规则：任一侧为负、或两侧全为 0 → 不判异常（缺失 usage 不误报）；
// 分母取平台总量（prompt+completion）；分母为 0 但上游非 0 → 视为 100% 异常。
func ComputeTokenDiff(upstreamPrompt, upstreamCompletion, upstreamCached, platformPrompt, platformCompletion, platformCached int, thresholdPct float64) (float64, bool) {
	if upstreamPrompt < 0 || upstreamCompletion < 0 || upstreamCached < 0 ||
		platformPrompt < 0 || platformCompletion < 0 || platformCached < 0 {
		return 0, false
	}
	upTotal := upstreamPrompt + upstreamCompletion
	platTotal := platformPrompt + platformCompletion
	if upTotal == 0 && platTotal == 0 {
		return 0, false
	}
	if platTotal == 0 {
		return 100, true
	}
	diff := math.Abs(float64(upTotal-platTotal)) / float64(platTotal) * 100
	th := thresholdPct
	if th <= 0 {
		th = 20
	}
	return diff, diff > th
}

// diagnoseWhere 拼装诊断查询的 WHERE 与参数（列名均为固定字面量，值走占位符）。
func diagnoseWhere(f DiagnoseFilter, alias string) (string, []any) {
	col := ""
	if alias != "" {
		col = alias + "."
	}
	where := col + "created_at >= ? AND " + col + "created_at < ?"
	args := []any{f.From.Format("2006-01-02 15:04:05"), f.To.Format("2006-01-02 15:04:05")}
	if f.Model != "" {
		where += " AND " + col + "model = ?"
		args = append(args, f.Model)
	}
	if f.SourceID > 0 {
		where += " AND " + col + "source_id = ?"
		args = append(args, f.SourceID)
	}
	if f.AccountID > 0 {
		where += " AND " + col + "source_key_id = ?"
		args = append(args, f.AccountID)
	}
	if f.UserID > 0 {
		where += " AND " + col + "client_key_id IN (SELECT id FROM client_keys WHERE user_id = ?)"
		args = append(args, f.UserID)
	}
	return where, args
}

// DiagnoseErrors 按错误桶聚合最近窗口内的失败请求，并给出每类样本 request_id。
func (a *App) DiagnoseErrors(f DiagnoseFilter) (map[string]any, error) {
	empty := map[string]any{"buckets": []map[string]any{}, "total": 0}
	if a == nil || a.DB == nil {
		return empty, nil
	}
	f = f.Normalize(a.Now())
	where, args := diagnoseWhere(f, "")
	where += " AND status = 0"
	sel := "'' AS error_reason, 0 AS upstream_status"
	if a.columnExists("request_logs", "error_reason") {
		sel = "COALESCE(error_reason, '') AS error_reason, COALESCE(upstream_status, 0) AS upstream_status"
	}
	rows, err := a.DB.Query(
		"SELECT "+sel+", COUNT(*) AS cnt FROM request_logs WHERE "+where+
			" GROUP BY error_reason, upstream_status ORDER BY cnt DESC LIMIT 50", args...)
	if err != nil {
		return empty, err
	}
	buckets := make([]map[string]any, 0, len(rows))
	maxBucket := 8
	perBucket := map[string]int{}
	total := 0
	for _, m := range rows {
		reason := alertStrOf(m, "error_reason")
		ust := alertIntOf(m, "upstream_status", 0)
		cnt := alertIntOf(m, "cnt", 0)
		total += cnt
		b := ErrorClassBucket(reason, ust)
		if perBucket[b] >= maxBucket {
			continue
		}
		perBucket[b]++
		buckets = append(buckets, map[string]any{
			"bucket": b, "error_reason": reason, "upstream_status": ust, "count": cnt,
		})
	}
	return map[string]any{"buckets": buckets, "total": total, "from": f.From, "to": f.To}, nil
}

// TokenDiffReport 对比平台 usage 与估算值（est_prompt_tokens）标记异常样本，只读不改计费。
// 口径：request_logs 未存上游原始 usage，这里用「平台实际 prompt_tokens vs 估算
// est_prompt_tokens」作代理指标；上游 usage 落库后可直接替换数据源。
func (a *App) TokenDiffReport(f DiagnoseFilter, thresholdPct float64) (map[string]any, error) {
	if thresholdPct <= 0 {
		thresholdPct = 20
	}
	empty := map[string]any{"samples": []map[string]any{}, "abnormal": 0, "checked": 0, "threshold_pct": thresholdPct}
	if a == nil || a.DB == nil {
		return empty, nil
	}
	f = f.Normalize(a.Now())
	if !a.columnExists("request_logs", "est_prompt_tokens") {
		return empty, nil
	}
	where, args := diagnoseWhere(f, "")
	where += " AND status = 1 AND prompt_tokens > 0 AND est_prompt_tokens > 0"
	rows, err := a.DB.Query(
		"SELECT request_id, model, prompt_tokens, est_prompt_tokens, source_id, created_at "+
			"FROM request_logs WHERE "+where+" ORDER BY id DESC LIMIT ?",
		append(args, f.Limit*4)...)
	if err != nil {
		return empty, err
	}
	checked, abnormal := 0, 0
	samples := make([]map[string]any, 0, f.Limit)
	for _, m := range rows {
		checked++
		up := alertIntOf(m, "est_prompt_tokens", 0)
		plat := alertIntOf(m, "prompt_tokens", 0)
		diff, bad := ComputeTokenDiff(up, 0, 0, plat, 0, 0, thresholdPct)
		if !bad {
			continue
		}
		abnormal++
		if len(samples) < f.Limit {
			samples = append(samples, map[string]any{
				"request_id": alertStrOf(m, "request_id"), "model": alertStrOf(m, "model"),
				"prompt_tokens": plat, "est_prompt_tokens": up,
				"diff_pct": math.Round(diff*100) / 100, "created_at": alertStrOf(m, "created_at"),
			})
		}
	}
	return map[string]any{
		"samples": samples, "abnormal": abnormal, "checked": checked,
		"threshold_pct": thresholdPct, "from": f.From, "to": f.To,
	}, nil
}

// ProviderAccountStats 按源/上游账号聚合成功率与延迟（空数据返回空数组不报错）。
func (a *App) ProviderAccountStats(f DiagnoseFilter) (map[string]any, error) {
	empty := map[string]any{"sources": []map[string]any{}, "accounts": []map[string]any{}}
	if a == nil || a.DB == nil {
		return empty, nil
	}
	f = f.Normalize(a.Now())
	where, args := diagnoseWhere(f, "")
	rows, err := a.DB.Query(
		"SELECT COALESCE(source_id, 0) AS sid, COUNT(*) AS total, "+
			"SUM(CASE WHEN status = 1 THEN 1 ELSE 0 END) AS ok, "+
			"AVG(CASE WHEN response_ms > 0 THEN response_ms ELSE NULL END) AS avg_ms "+
			"FROM request_logs WHERE "+where+" AND status <> 2 GROUP BY sid ORDER BY total DESC LIMIT ?",
		append(args, f.Limit)...)
	if err != nil {
		return empty, err
	}
	sources := make([]map[string]any, 0, len(rows))
	for _, m := range rows {
		sid := alertIntOf(m, "sid", 0)
		total := alertIntOf(m, "total", 0)
		ok := alertIntOf(m, "ok", 0)
		rate := 0.0
		if total > 0 {
			rate = math.Round(float64(ok)/float64(total)*10000) / 100
		}
		sources = append(sources, map[string]any{
			"source_id": sid, "total": total, "ok": ok, "fail": total - ok,
			"success_rate": rate, "avg_ms": math.Round(alertFloatOf(m, "avg_ms", 0)*100) / 100,
		})
	}
	arows, err := a.DB.Query(
		"SELECT COALESCE(source_key_id, 0) AS kid, COALESCE(source_id, 0) AS sid, COUNT(*) AS total, "+
			"SUM(CASE WHEN status = 1 THEN 1 ELSE 0 END) AS ok "+
			"FROM request_logs WHERE "+where+" AND status <> 2 GROUP BY kid, sid ORDER BY total DESC LIMIT ?",
		append(args, f.Limit)...)
	accounts := make([]map[string]any, 0)
	if err == nil {
		for _, m := range arows {
			total := alertIntOf(m, "total", 0)
			ok := alertIntOf(m, "ok", 0)
			rate := 0.0
			if total > 0 {
				rate = math.Round(float64(ok)/float64(total)*10000) / 100
			}
			accounts = append(accounts, map[string]any{
				"source_key_id": alertIntOf(m, "kid", 0), "source_id": alertIntOf(m, "sid", 0),
				"total": total, "ok": ok, "fail": total - ok, "success_rate": rate,
			})
		}
	}
	return map[string]any{"sources": sources, "accounts": accounts, "from": f.From, "to": f.To}, nil
}

// UsageCostStats 按用户/模型/源聚合请求数、token 与 cost（只读 SUM，不改账务）。
// cost 口径：request_logs.cost 由 writeRequestLogCost 回写（原价，非实收）。
func (a *App) UsageCostStats(f DiagnoseFilter) (map[string]any, error) {
	empty := map[string]any{"by_user": []map[string]any{}, "by_model": []map[string]any{}, "by_source": []map[string]any{}}
	if a == nil || a.DB == nil {
		return empty, nil
	}
	f = f.Normalize(a.Now())
	where, args := diagnoseWhere(f, "r")
	run := func(groupExpr string, limit int) []map[string]any {
		qargs := append(append([]any{}, args...), limit)
		rows, err := a.DB.Query(
			"SELECT "+groupExpr+" AS k, COUNT(*) AS total, "+
				"COALESCE(SUM(r.prompt_tokens),0) AS pt, COALESCE(SUM(r.completion_tokens),0) AS ct, "+
				"COALESCE(SUM(r.cached_tokens),0) AS cache, COALESCE(SUM(r.cost),0) AS cost "+
				"FROM request_logs r WHERE "+where+" AND r.status <> 2 GROUP BY k ORDER BY total DESC LIMIT ?", qargs...)
		if err != nil {
			return []map[string]any{}
		}
		out := make([]map[string]any, 0, len(rows))
		for _, m := range rows {
			out = append(out, map[string]any{
				"key": alertStrOf(m, "k"), "requests": alertIntOf(m, "total", 0),
				"prompt_tokens": alertIntOf(m, "pt", 0), "completion_tokens": alertIntOf(m, "ct", 0),
				"cached_tokens": alertIntOf(m, "cache", 0),
				"cost":          math.Round(alertFloatOf(m, "cost", 0)*1e6) / 1e6,
			})
		}
		return out
	}
	return map[string]any{
		"by_user":   run("CAST(COALESCE(r.client_key_id, 0) AS CHAR)", f.Limit),
		"by_model":  run("COALESCE(r.model, '')", f.Limit),
		"by_source": run("CAST(COALESCE(r.source_id, 0) AS CHAR)", f.Limit),
		"from":      f.From, "to": f.To,
	}, nil
}
