// 本文件由 adminextra.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"sort"
	"strings"
)

// publicModels 公开模型清单（按计费归一后的模型名聚合，列出哪些渠道提供它）
func (s *Server) publicModels(w http.ResponseWriter) {
	rows, err := s.App.DB.Query(
		`SELECT id, name, models FROM api_sources
		 WHERE status = 1 AND user_id IS NULL ORDER BY priority ASC, id ASC`)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "查询失败"})
		return
	}
	type agg struct {
		Channels []string
		Aliases  []string
	}
	m := map[string]*agg{}
	for _, r := range rows {
		chName := strOf(r, "name")
		for _, raw := range app.JSONStrings(strOf(r, "models")) {
			raw = strings.TrimSpace(raw)
			if raw == "" || raw == "*" {
				continue
			}
			canon := app.BillingModelCanonical(raw)
			if m[canon] == nil {
				m[canon] = &agg{}
			}
			if !containsStr(m[canon].Channels, chName) {
				m[canon].Channels = append(m[canon].Channels, chName)
			}
			if raw != canon && !containsStr(m[canon].Aliases, raw) {
				m[canon].Aliases = append(m[canon].Aliases, raw)
			}
		}
	}
	out := make([]map[string]any, 0, len(m))
	for id, a := range m {
		al := a.Aliases
		if al == nil {
			al = []string{}
		}
		out = append(out, map[string]any{"id": id, "channels": a.Channels, "aliases": al})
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

// containsStr 切片是否含某字符串
func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// handlePublicAPI api/public.php 入口（无需认证）
func (s *Server) handlePublicAPI(w http.ResponseWriter, r *http.Request) {
	route := r.URL.Query().Get("route")
	s.handlePublicExtra(w, r, route)
}
