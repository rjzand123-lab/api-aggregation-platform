// 输入预算探测的后台接口（从 admin-source-test.go 拆出，原文件超 200 行）。
//
// 与 app/inputbudget*.go 的分工：那边是算法与探测本体，这里只做 HTTP 封装。
package httpsrv

import (
	"net/http"
)

// adminSourceProbeInputBudget 探测该源各模型的实际输入上限
//
// 两种模式：
//
//	dry_run=true（默认）→ 只用历史日志反推，零成本，返回结论不落库
//	dry_run=false       → 落库（历史反推 + 对推不出的主动探测）
//
// 为什么默认 dry_run：主动探测要发真实大请求、消耗上游额度。
// 管理员应该先看到「历史能推出什么」再决定要不要花额度去探。
func (s *Server) adminSourceProbeInputBudget(w http.ResponseWriter, r *http.Request, src map[string]any, body map[string]any) {
		// 探测该源各模型的**实际输入上限**（与标称 context_window 不同）
		//
		// 两种模式：
		//   dry_run=true（默认）→ 只用历史日志反推，零成本，返回结论不落库
		//   dry_run=false       → 落库（历史反推 + 对推不出的主动探测）
		//
		// 为什么默认 dry_run：主动探测要发真实大请求、消耗上游额度。
		// 管理员应该先看到「历史能推出什么」再决定要不要花额度去探。
		// 默认 dry_run=true（安全默认）：只有显式传 dry_run=false 才落库。
		// 用「值等于 false 才执行」而不是 boolOf，避免引入新的解析辅助。
		dryRun := true
		if v, ok := body["dry_run"].(bool); ok {
			dryRun = v
		}
		sid := appInt(src, "id")
		if dryRun {
			samples, err := s.App.QueryInputBudgetSamples(30)
			if err != nil {
				apiErr(w, "查询历史样本失败", 500)
				return
			}
			rows := make([]map[string]any, 0, len(samples))
			for _, sm := range samples {
				if sm.SourceID != sid {
					continue
				}
				rows = append(rows, map[string]any{
					"model":          sm.Model,
					"ok_count":       sm.OkCount,
					"max_ok_tokens":  sm.MaxOkTokens,
					"zero_count":     sm.ZeroCount,
					"min_zero_tokens": sm.MinZeroTokens,
					"derived":        s.App.DeriveInputBudgetFor(sm),
					"context_window": s.App.ModelCapInt(sid, sm.Model, "context_window"),
					"current_budget": s.App.ModelCapInt(sid, sm.Model, "input_budget_tokens"),
				})
			}
			apiOK(w, map[string]any{"dry_run": true, "rows": rows})
			return
		}
		// 真实执行：先历史反推，再对推不出的主动探测
		backfilled := s.App.BackfillInputBudgets(30)
		probed := s.App.ProbeInputBudgetForSourceSync(sid)
		apiOK(w, map[string]any{
			"dry_run":    false,
			"backfilled": backfilled,
			"probed":     probed,
		})
}
