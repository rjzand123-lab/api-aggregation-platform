// 上下文/思考诊断查询（阶段 5，任务 5.11）：估算值与真实 Usage 对比统计。
//
// 只在管理端诊断调用，不在请求热路径上；DB 不可用/缺列时返回带 error 的地图，
// 不 panic、不阻塞。估算值列 est_prompt_tokens 与真实列 prompt_tokens 严格分开，
// 这里只做对比，不会把估算写回真实列。
package app

import (
	"encoding/json"
	"strings"
)

// ContextDiagByRequestID 按 request_id 读取该请求的上下文/思考诊断字段。
//
// 返回字段：id、model、prompt_tokens、completion_tokens、est_prompt_tokens、
// est_estimator_id、thinking_*、context_*；查询失败返回 {"error": "..."}。
func (a *App) ContextDiagByRequestID(requestID string) map[string]any {
	if a == nil || a.DB == nil {
		return map[string]any{"error": "数据库不可用"}
	}
	rid := strings.TrimSpace(requestID)
	if rid == "" {
		return map[string]any{"error": "request_id 不能为空"}
	}
	row, err := a.DB.QueryRow(
		`SELECT id, model, prompt_tokens, completion_tokens,
		        est_prompt_tokens, est_completion_tokens, est_estimator_id,
		        thinking_spec_json, thinking_downgrade,
		        context_trim_json, context_budget_json,
		        created_at
		   FROM request_logs WHERE request_id = ? ORDER BY id DESC LIMIT 1`,
		truncateUTF8(rid, 64))
	if err != nil || row == nil {
		if err != nil {
			return map[string]any{"error": "查询失败：" + err.Error()}
		}
		return map[string]any{"error": "未找到该请求"}
	}
	out := map[string]any{
		"request_id":          rid,
		"id":                  row["id"],
		"model":               row["model"],
		"prompt_tokens":       row["prompt_tokens"],
		"completion_tokens":   row["completion_tokens"],
		"est_prompt_tokens":   row["est_prompt_tokens"],
		"est_completion_tokens": row["est_completion_tokens"],
		"est_estimator_id":    row["est_estimator_id"],
		"thinking_spec":       parseDiagJSON(row["thinking_spec_json"]),
		"thinking_downgrade":  row["thinking_downgrade"],
		"context_trim":        parseDiagJSON(row["context_trim_json"]),
		"context_budget":      parseDiagJSON(row["context_budget_json"]),
		"created_at":          row["created_at"],
	}
	// 估算误差率：真实值 > 0 时才计算，避免 0 除。
	if real := intOf(row, "prompt_tokens"); real > 0 {
		est := intOf(row, "est_prompt_tokens")
		if est > 0 {
			out["prompt_error"] = est - real
			out["prompt_error_rate"] = float64(est-real) / float64(real)
		}
	}
	return out
}

// parseDiagJSON 诊断 JSON 列解析为对象；空/非法原样返回字符串。
func parseDiagJSON(v any) any {
	s, ok := v.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return nil
	}
	var m any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return s
	}
	return m
}

// ContextEstimatorErrorStats 统计最近 days 天估算值与真实 prompt_tokens 的误差。
//
// 样本要求：est_prompt_tokens 与 prompt_tokens 都 > 0；按 est_estimator_id 分组。
// 返回 {days, samples, mae, mean_error_rate, by_estimator:{...}}；
// DB 不可用/缺列/无样本分别返回 error 或空统计，不 panic。
func (a *App) ContextEstimatorErrorStats(days int) map[string]any {
	if a == nil || a.DB == nil {
		return map[string]any{"error": "数据库不可用"}
	}
	if days <= 0 {
		days = 7
	}
	if days > 90 {
		days = 90
	}
	since := a.Now().AddDate(0, 0, -days).In(a.locOrUTC()).Format("2006-01-02 15:04:05")
	rows, err := a.DB.Query(
		`SELECT est_estimator_id, est_prompt_tokens, prompt_tokens
		   FROM request_logs
		  WHERE created_at >= ?
		    AND est_prompt_tokens IS NOT NULL AND est_prompt_tokens > 0
		    AND prompt_tokens > 0`,
		since)
	if err != nil {
		return map[string]any{"error": "查询失败：" + err.Error()}
	}
	type agg struct {
		n        int
		absErr   int64
		signed   int64
		realSum  int64
		estSum   int64
	}
	byEst := map[string]*agg{}
	total := &agg{}
	for _, row := range rows {
		est := intOf(row, "est_prompt_tokens")
		real := intOf(row, "prompt_tokens")
		if est <= 0 || real <= 0 {
			continue
		}
		key := strings.TrimSpace(strOf(row, "est_estimator_id"))
		if key == "" {
			key = "unknown"
		}
		g := byEst[key]
		if g == nil {
			g = &agg{}
			byEst[key] = g
		}
		diff := int64(est - real)
		abs := diff
		if abs < 0 {
			abs = -abs
		}
		for _, x := range []*agg{g, total} {
			x.n++
			x.absErr += abs
			x.signed += diff
			x.realSum += int64(real)
			x.estSum += int64(est)
		}
	}
	wrap := func(x *agg) map[string]any {
		if x.n == 0 {
			return map[string]any{"samples": 0}
		}
		mae := float64(x.absErr) / float64(x.n)
		rate := 0.0
		if x.realSum > 0 {
			rate = float64(x.absErr) / float64(x.realSum)
		}
		return map[string]any{
			"samples":         x.n,
			"mae":             mae,
			"mean_signed_err": float64(x.signed) / float64(x.n),
			"mean_error_rate": rate,
			"real_sum":        x.realSum,
			"est_sum":         x.estSum,
		}
	}
	by := map[string]any{}
	for k, g := range byEst {
		by[k] = wrap(g)
	}
	out := wrap(total)
	out["days"] = days
	out["by_estimator"] = by
	if total.n == 0 {
		out["note"] = "样本不足：需要 est_prompt_tokens 与 prompt_tokens 同时 > 0"
	}
	return out
}
