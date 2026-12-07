// 管理端代理路由：代理配置读写与 mihomo 控制。
//
// 从 admincore.go 拆出（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

// adminProxy 代理与 mihomo 管理
func (s *Server) adminProxy(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "proxy_get":
		apiOK(w, s.App.ProxyGet())

	case "proxy_save":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		cfg := app.ProxyConfig{
			Mode:              app.OrDefault(strOf(body, "mode"), "manual"),
			Type:              strOf(body, "type"),
			Host:              strOf(body, "host"),
			Port:              appInt(body, "port"),
			User:              strOf(body, "user"),
			Pass:              strOf(body, "pass"),
			TunEnable:         app.BoolToIntVal(body["tun_enable"]) == 1,
			SpeedTestInterval: appInt(body, "speed_test_interval"),
			SpeedTestURL:      strOf(body, "speed_test_url"),
		}
		// sub_url 可以是字符串（换行/逗号分隔）或数组
		switch v := body["sub_url"].(type) {
		case string:
			for _, u := range strings.FieldsFunc(v, func(c rune) bool {
				return c == '\n' || c == '\r' || c == ','
			}) {
				if u = strings.TrimSpace(u); u != "" {
					cfg.SubURL = append(cfg.SubURL, u)
				}
			}
		case []any:
			for _, u := range v {
				if str, ok := u.(string); ok && strings.TrimSpace(str) != "" {
					cfg.SubURL = append(cfg.SubURL, str)
				}
			}
		}
		if err := s.App.ProxySave(cfg); err != nil {
			// 参数校验与写文件失败都从这里出来；对外只保留可操作的一句，
			// 原文（含文件绝对路径）只进日志。
			serverErr(w, r, "admin_proxy_save", "保存代理配置失败，请检查订阅链接与端口后重试", err)
			return
		}
		apiOK(w, map[string]any{})

	case "mihomo_control":
		body, _ := decodeJSONBody(r)
		action := app.OrDefault(strOf(body, "action"), "status")
		msg, err := s.App.MihomoControl(action)
		if err != nil {
			serverErr(w, r, "admin_mihomo", "操作失败，请稍后重试", err)
			return
		}
		apiOK(w, map[string]any{
			"message": msg,
			"running": app.ProxyMihomoRunning(),
		})

	case "proxy_nodes":
		running, nodes, groups, aiNow := s.App.MihomoNodes()
		apiOK(w, map[string]any{
			"running": running,
			"nodes":   nodes,
			"groups":  groups,
			"ai_now":  aiNow,
		})

	case "proxy_node_select":
		body, _ := decodeJSONBody(r)
		group := app.OrDefault(strOf(body, "group"), "AI服务")
		node := strings.TrimSpace(strOf(body, "node"))
		if node == "" {
			apiErr(w, "节点名不能为空", 400)
			return
		}
		if !s.App.MihomoSelect(group, node) {
			apiErr(w, "切换节点失败（mihomo 未运行或节点不存在）", 500)
			return
		}
		apiOK(w, map[string]any{"now": node})
	}
}
