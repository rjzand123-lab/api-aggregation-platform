// 管理端：客户端身份句改写按渠道开关。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

func (s *Server) adminSettingsPromptUnflagSettings(w http.ResponseWriter, r *http.Request) {
	enabled := s.App.PromptUnflagEnabledProtocols()
	list := make([]map[string]any, 0, len(app.PromptUnflagChannels()))
	for _, c := range app.PromptUnflagChannels() {
		list = append(list, map[string]any{
			"id": c.ID, "name": c.Name, "relay": c.Relay, "enabled": enabled[c.ID],
		})
	}
	apiOK(w, map[string]any{"channels": list})
}

func (s *Server) adminSettingsPromptUnflagSet(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	known := make(map[string]bool, len(app.PromptUnflagChannels()))
	for _, c := range app.PromptUnflagChannels() {
		known[c.ID] = true
	}
	raw, _ := body["channels"].([]any)
	picked := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, v := range raw {
		id, _ := v.(string)
		id = strings.ToLower(strings.TrimSpace(id))
		if !known[id] {
			apiErr(w, "包含未知渠道", 400)
			return
		}
		if !seen[id] {
			seen[id] = true
			picked = append(picked, id)
		}
	}
	if err := s.App.SettingPut(app.SettingPromptUnflagProtocols, strings.Join(picked, ",")); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	apiOK(w, map[string]any{"channels": picked})
}
