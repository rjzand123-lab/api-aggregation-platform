// 阶段 8 T8.9/T8.10/T8.12/T8.13：管理端诊断与统计接口（只读聚合，RBAC 只读权限点）。
package httpsrv

import (
	"net/http"
	"strings"
	"time"

	"aiapigo/internal/app"
)

// adminMetricsHandler 诊断/统计路由统一入口（按 route 分流）。
// 全部只读：diagnose_errors / token_diff / provider_stats / usage_stats。
func adminMetricsHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, _ *session) {
	f := diagnoseFilterFromQuery(r)
	switch route {
	case "diagnose_errors":
		out, err := s.App.DiagnoseErrors(f)
		if err != nil {
			apiErr(w, "统计失败，请稍后再试", 500)
			return
		}
		apiOK(w, out)
	case "token_diff":
		out, err := s.App.TokenDiffReport(f, 20)
		if err != nil {
			apiErr(w, "统计失败，请稍后再试", 500)
			return
		}
		apiOK(w, out)
	case "provider_stats":
		out, err := s.App.ProviderAccountStats(f)
		if err != nil {
			apiErr(w, "统计失败，请稍后再试", 500)
			return
		}
		apiOK(w, out)
	case "usage_stats":
		out, err := s.App.UsageCostStats(f)
		if err != nil {
			apiErr(w, "统计失败，请稍后再试", 500)
			return
		}
		apiOK(w, out)
	case "dashboard_metrics":
		out, err := s.App.DashboardMetrics(f)
		if err != nil {
			apiErr(w, "统计失败，请稍后再试", 500)
			return
		}
		apiOK(w, out)
	default:
		apiErr(w, "未知接口: "+route, 404)
	}
}

// diagnoseFilterFromQuery 从 query 构造筛选条件（白名单参数，非法值按零值/默认处理）。
// 支持 from/to（YYYY-MM-DD 或 YYYY-MM-DD HH:MM:SS 或 RFC3339）、hours、model、
// source_id、account_id、user_id、limit。
func diagnoseFilterFromQuery(r *http.Request) app.DiagnoseFilter {
	q := r.URL.Query()
	f := app.DiagnoseFilter{
		Model:     strings.TrimSpace(q.Get("model")),
		SourceID:  queryInt(r, "source_id"),
		AccountID: queryInt(r, "account_id"),
		UserID:    queryInt(r, "user_id"),
		Hours:     queryInt(r, "hours"),
		Limit:     queryInt(r, "limit"),
	}
	if len(f.Model) > 100 {
		f.Model = f.Model[:100]
	}
	if t, ok := parseDiagnoseTime(q.Get("from")); ok {
		f.From = t
	}
	if t, ok := parseDiagnoseTime(q.Get("to")); ok {
		f.To = t
	}
	return f
}

// parseDiagnoseTime 解析时间参数：兼容日期、日期时间与 RFC3339 三种常见写法。
func parseDiagnoseTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02",
	} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
