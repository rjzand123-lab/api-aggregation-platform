// Qoder 高级设置读写（2026-12-23）：relay_qoder_settings。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// adminRelayQoderSettings relay_qoder_settings：历史思考保留 + 排队等待上限。
func (s *Server) adminRelayQoderSettings(w http.ResponseWriter, r *http.Request, body map[string]any) {
	if len(body) == 0 {
		apiOK(w, map[string]any{
			"preserve_thinking": s.App.SettingInt(app.QoderPreserveThinkingKey, 1) != 0,
			"queue_max_wait":    s.App.SettingInt(app.QueueMaxWaitKey, 600),
		})
		return
	}
	if v, ok := body["preserve_thinking"]; ok {
		flag := 0
		if b, ok := v.(bool); ok && b {
			flag = 1
		}
		if err := s.App.SettingPut(app.QoderPreserveThinkingKey, app.Itoa(flag)); err != nil {
			serverErr(w, r, "relay_qoder_settings", "保存失败，请稍后重试", err)
			return
		}
	}
	if v, ok := body["queue_max_wait"]; ok {
		sec := appInt(map[string]any{"v": v}, "v")
		if sec < 30 || sec > 3600 {
			apiErr(w, "排队等待上限需在 30 到 3600 秒之间", 400)
			return
		}
		if err := s.App.SettingPut(app.QueueMaxWaitKey, app.Itoa(sec)); err != nil {
			serverErr(w, r, "relay_qoder_settings", "保存失败，请稍后重试", err)
			return
		}
	}
	apiOK(w, map[string]any{
		"preserve_thinking": s.App.SettingInt(app.QoderPreserveThinkingKey, 1) != 0,
		"queue_max_wait":    s.App.SettingInt(app.QueueMaxWaitKey, 600),
	})
}
