// WorkBuddy 历史思考开关的读写（全局设置，仅管理端）。
// 对应官方插件的 dropAllThinking：默认剥离历史思考，可改为保留回放。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// adminRelayWbThinking relay_wb_thinking：读/写「剥离历史思考」开关。
func (s *Server) adminRelayWbThinking(w http.ResponseWriter, r *http.Request, body map[string]any) {
	if _, ok := body["drop"]; !ok {
		apiOK(w, map[string]any{"drop": s.App.SettingInt(app.WorkBuddyDropThinkingKey, 1) != 0})
		return
	}
	v := 0
	if b, ok := body["drop"].(bool); ok && b {
		v = 1
	}
	if err := s.App.SettingPut(app.WorkBuddyDropThinkingKey, app.Itoa(v)); err != nil {
		serverErr(w, r, "admin_relay_wb_thinking", "保存失败，请稍后重试", err)
		return
	}
	apiOK(w, map[string]any{"drop": v == 1})
}
