package httpsrv

import (
	"aiapigo/internal/settings"
	"net/http"
)

func init() {
	registerAdminModule("config", "配置中心", map[string]adminRoute{
		"config_schema": {h: adminConfig, ro: true, perm: "settings:read"},
		"config_get":    {h: adminConfig, ro: true, perm: "settings:read"},
		"config_set":    {h: adminConfig, perm: "settings:write"},
	})
}
func adminConfig(s *Server, w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "config_schema":
		list := settings.All()
		values, err := s.App.SettingSnapshot(list)
		if err != nil {
			apiErr(w, "读取配置失败", 500)
			return
		}
		apiOK(w, map[string]any{"specs": list, "values": values})
	case "config_get":
		key := r.URL.Query().Get("key")
		spec, ok := settings.Get(key)
		if !ok {
			apiErr(w, "未知配置", 400)
			return
		}
		values, err := s.App.SettingSnapshot([]settings.Spec{spec})
		if err != nil {
			apiErr(w, "读取配置失败", 500)
			return
		}
		apiOK(w, map[string]any{"key": key, "value": values[key]})
	case "config_set":
		body, err := decodeJSONBody(r)
		key, _ := body["key"].(string)
		value, ok := body["value"].(string)
		spec, known := settings.Get(key)
		if err != nil || !known || spec.Restricted || !ok {
			apiErr(w, "配置键或值无效", 400)
			return
		}
		if _, err = settings.Validate(spec, value); err != nil {
			apiErr(w, "配置值类型或范围错误", 400)
			return
		}
		if err = s.App.SettingSetSpec(key, value); err != nil {
			apiErr(w, "保存配置失败", 500)
			return
		}
		apiOK(w, map[string]any{"key": key, "hot_reload": spec.HotReload})
	}
}
