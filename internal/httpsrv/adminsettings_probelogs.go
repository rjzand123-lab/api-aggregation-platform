// 管理端：自动探测记录查询（route=probe_logs），供「质量保障」卡片展示。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// adminSettingsExtProbeLogs 最近探测记录，按时间倒序。
func (s *Server) adminSettingsExtProbeLogs(w http.ResponseWriter, r *http.Request) {
	limit := app.AtoiSafe(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.App.DB.Query(
		`SELECT id, kind, source_id, source_name, model, ok, tokens, steps, note, created_at
		   FROM probe_logs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		apiErr(w, "查询探测记录失败", 500)
		return
	}
	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, map[string]any{
			"id":          appInt(row, "id"),
			"kind":        strOf(row, "kind"),
			"source_id":   appInt(row, "source_id"),
			"source_name": strOf(row, "source_name"),
			"model":       strOf(row, "model"),
			"ok":          appInt(row, "ok") == 1,
			"tokens":      appInt(row, "tokens"),
			"steps":       appInt(row, "steps"),
			"note":        strOf(row, "note"),
			"created_at":  strOf(row, "created_at"),
		})
	}
	apiOK(w, map[string]any{"list": list})
}
