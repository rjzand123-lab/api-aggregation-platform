// 管理端代理路由：代理配置读写与 mihomo 控制。
//
// 从 admincore.go 拆出（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
	"unicode"
)

// proxyTypeAllowed 手动代理的类型白名单：与前端下拉一致，数据面只特判 socks5。
func proxyTypeAllowed(t string) bool {
	switch t {
	case "http", "https", "socks5", "socks4":
		return true
	}
	return false
}

// proxyGroupAllowed 分组名白名单：用 unicode.IsLetter 以兼容中文分组名，
// 拒绝斜杠、点、百分号等路径穿越字符。
func proxyGroupAllowed(g string) bool {
	if g == "" || len(g) > 64 {
		return false
	}
	for _, c := range g {
		if unicode.IsLetter(c) || unicode.IsDigit(c) || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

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
		// mode / type 白名单：合法取值见前端下拉与 internal/app/proxy.go。
		mode := app.OrDefault(strings.TrimSpace(strOf(body, "mode")), "manual")
		if mode != "manual" && mode != "mihomo" {
			apiErr(w, "代理模式只能是 manual 或 mihomo", 400)
			return
		}
		ptype := strings.ToLower(strings.TrimSpace(strOf(body, "type")))
		if ptype != "" && !proxyTypeAllowed(ptype) {
			apiErr(w, "代理类型只能是 http / https / socks5 / socks4", 400)
			return
		}
		cfg := app.ProxyConfig{
			Mode:              mode,
			Type:              ptype,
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
		group := app.OrDefault(strings.TrimSpace(strOf(body, "group")), "AI服务")
		// 分组名直接拼进 mihomo API 路径（internal/app/proxy_part2.go:145
		// `/proxies/" + group`），未转义时 "../.." 可打到其它 API 路径。
		// 这里用**字符集白名单**而不是 url.PathEscape：PathEscape 会把
		// "." 原样留下（PathEscape("..") == ".."），挡不住路径穿越；
		// 白名单直接拒掉斜杠、点、百分号与控制字符（2026-12-09 审计修复 #10）。
		if !proxyGroupAllowed(group) {
			apiErr(w, "分组名只能包含字母、数字、下划线或短横线", 400)
			return
		}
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

	case "account_proxy_get":
		apiOK(w, map[string]any{
			"map": s.App.AccountProxyMap(),
			"base_port": app.AccountProxyPortBase,
		})

	case "account_proxy_set":
		body, _ := decodeJSONBody(r)
		accountKey := strings.TrimSpace(strOf(body, "account_key"))
		node := strings.TrimSpace(strOf(body, "node"))
		if accountKey == "" {
			apiErr(w, "缺少账号标识", 400)
			return
		}
		if err := s.App.SetAccountProxy(accountKey, node); err != nil {
			serverErr(w, r, "account_proxy_set", "保存账号出口失败", err)
			return
		}
		apiOK(w, map[string]any{"account_key": accountKey, "node": node})
	}
}
