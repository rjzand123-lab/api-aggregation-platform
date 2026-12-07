// 本文件由 adminextra.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"sort"
	"strings"
)

// publicModels 公开模型清单（按计费归一后的模型名聚合）
//
// 2026-12-07 审查修复：这里原先未登录就返回每个模型的 channels（渠道名，
// 即上游厂商/中转名）与 aliases（源内模型名 → 上游真实模型名），
// 等于把「哪条渠道提供哪个模型」「对外名背后是什么上游名」全公开。
//
// 现在对外只给「模型 id + 能提供它的渠道条数」：
//   - 前端只需要条数（多源冗余徽标 / 排序），不需要渠道身份；
//   - 条数不泄露供应链，但保留了「这个模型有几路冗余」这个运营承诺。
//
// channels/aliases 两个字段**不再输出**（前端已同步改读 count）。
func (s *Server) publicModels(w http.ResponseWriter, r *http.Request) {
	rows, err := s.App.DB.Query(
		`SELECT id, models FROM api_sources
		 WHERE status = 1 AND user_id IS NULL ORDER BY priority ASC, id ASC`)
	if err != nil {
		// 固定文案：驱动原文只进日志，不进匿名响应
		logErr("public_models", r, "查询公开模型清单失败", err)
		writeJSON(w, 500, map[string]any{"error": "查询失败"})
		return
	}
	// 每归一模型 → 提供它的不同源 id 集合（用 id 去重，不是用名字：
	// 两个渠道同名时用名字会少算一路冗余）
	counts := map[string]map[int]struct{}{}
	for _, row := range rows {
		sid := appInt(row, "id")
		for _, raw := range app.JSONStrings(strOf(row, "models")) {
			raw = strings.TrimSpace(raw)
			if raw == "" || raw == "*" {
				continue
			}
			canon := app.BillingModelCanonical(raw)
			if counts[canon] == nil {
				counts[canon] = map[int]struct{}{}
			}
			counts[canon][sid] = struct{}{}
		}
	}
	out := make([]map[string]any, 0, len(counts))
	for id, set := range counts {
		out = append(out, map[string]any{"id": id, "count": len(set)})
	}
	// DeepSeek 排前面，其余按字典序
	sort.Slice(out, func(i, j int) bool {
		ai := strings.HasPrefix(strings.ToLower(out[i]["id"].(string)), "deepseek")
		bj := strings.HasPrefix(strings.ToLower(out[j]["id"].(string)), "deepseek")
		if ai != bj {
			return ai
		}
		return out[i]["id"].(string) < out[j]["id"].(string)
	})
	apiOK(w, map[string]any{"models": out})
}

// handlePublicAPI api/public.php 入口（无需认证）
func (s *Server) handlePublicAPI(w http.ResponseWriter, r *http.Request) {
	route := r.URL.Query().Get("route")
	s.handlePublicExtra(w, r, route)
}
