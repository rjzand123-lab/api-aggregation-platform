// 阶段 6（6.9）对账管理端路由：对账执行/记录、异常列表与处理。路由（adminHandlers）：
// reconcile_run POST：手动触发一次对账（kind=manual），返回本次结果；reconcile_runs GET：最近对账记录列表；
// finance_anomalies GET：异常列表（按 status/kind 筛选）；finance_anomaly_fix POST：处理一条异常（resolution 必填；
// balance_mismatch 不能自动调平——Adjust 无法消除 A-S 差，见 billingv2/reconcile.go）。
// 安全：全部需要管理员会话；写操作走统一 CSRF；SQL 参数化；异常/对账输出只读数据库字段，不拼用户输入进 SQL。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app/billingv2"
)

// adminReconcile 对账域管理路由统一入口
func (s *Server) adminReconcile(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	st := s.App.BillingV2Store()
	if st == nil {
		apiErr(w, "账本未初始化", 500)
		return
	}
	switch route {
	case "reconcile_run":
		if r.Method != http.MethodPost {
			apiErr(w, "仅支持 POST", 405)
			return
		}
		res, err := st.Reconcile(billingv2.ReconcileKindManual)
		if err != nil {
			serverErr(w, r, "reconcile_run", "对账执行失败", err)
			return
		}
		apiOK(w, map[string]any{
			"run_id":    res.RunID,
			"kind":      res.Kind,
			"status":    res.Status,
			"summary":   res.Summary,
			"anomalies": res.Anomalies,
		})

	case "reconcile_runs":
		runs, err := st.ListReconcileRuns(20)
		if err != nil {
			serverErr(w, r, "reconcile_runs", "查询对账记录失败", err)
			return
		}
		apiOK(w, map[string]any{"runs": runs})

	case "finance_anomalies":
		q := r.URL.Query()
		f := billingv2.AnomalyFilter{
			Status: strings.TrimSpace(q.Get("status")),
			Kind:   strings.TrimSpace(q.Get("kind")),
		}
		list, err := st.ListAnomalies(f)
		if err != nil {
			serverErr(w, r, "finance_anomalies", "查询异常失败", err)
			return
		}
		counts, _ := st.AnomalyCounts()
		apiOK(w, map[string]any{"anomalies": list, "counts": counts})

	case "finance_anomaly_fix":
		if r.Method != http.MethodPost {
			apiErr(w, "仅支持 POST", 405)
			return
		}
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		id := appInt(body, "id")
		if id <= 0 {
			apiErr(w, "参数错误：缺少异常 id", 400)
			return
		}
		resolution := strOf(body, "resolution")
		entry, err := st.FixAnomaly(int64(id), sess.Name, resolution)
		if err != nil {
			apiErr(w, err.Error(), 400)
			return
		}
		apiOK(w, map[string]any{"id": id, "entry": entry})
	}
}
