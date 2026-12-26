package httpsrv

import (
	"aiapigo/internal/app"
	"aiapigo/internal/ext"
	"aiapigo/internal/observability"
	"encoding/json"
	"io"
	"net/http"
)

func init() {
	routes := map[string]adminRoute{}
	for _, k := range []string{"plugins", "plugin_calls"} {
		routes[k] = adminRoute{ro: true, perm: "plugins:read", h: adminPlugins}
	}
	for _, k := range []string{"plugin_fetch_manifest", "plugin_save", "plugin_toggle", "plugin_test", "plugin_rotate_secret", "plugin_uninstall", "plugin_export"} {
		routes[k] = adminRoute{perm: "plugins:operate", h: adminPlugins}
	}
	registerAdminModule("plugins", "插件管理", routes)
}
func adminPlugins(s *Server, w http.ResponseWriter, r *http.Request, route string, sess *session) {
	w.Header().Set("Cache-Control", "no-store")
	if route == "plugins" || route == "plugin_calls" {
		rows, e := s.App.PluginList(route == "plugin_calls")
		if e != nil {
			apiErr(w, "读取失败", 503)
			return
		}
		apiOK(w, map[string]any{"items": rows})
		return
	}
	var p struct {
		app.PluginInput
		After int64 `json:"after"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || dec.Decode(&struct{}{}) != io.EOF {
		apiErr(w, "参数错误", 400)
		return
	}
	rid := observability.RequestIDFrom(r.Context())
	result := map[string]any{}
	var err error
	switch route {
	case "plugin_fetch_manifest":
		result["manifest"], err = ext.Fetch(r.Context(), p.Endpoint)
	case "plugin_test":
		_, err = s.App.PluginInvoke(r.Context(), p.ID, rid, "notifier", "send", map[string]any{"test": true})
	case "plugin_export":
		result["export_id"], err = s.App.EnqueuePluginExport(p.ID, rid, p.After)
	default:
		result, err = s.App.PluginChange(route, p.PluginInput)
	}
	if err != nil {
		apiErr(w, "插件策略拒绝、状态不符或服务不可用", 400)
		return
	}
	apiOK(w, result)
}
