// 本文件由 userapi.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"strings"
	"aiapigo/internal/app"
	"encoding/json"
	"net/http"
)

// userSourcesList 用户端源列表与模型列表
func (s *Server) userSourcesList(w http.ResponseWriter, r *http.Request, route string, sess *session, user map[string]any) {
	uid := appInt(user, "id")
	if route == "models" {
		rows := s.App.ModelsList(nil, &uid, nil, "chat")
		apiOK(w, map[string]any{"models": rows})
		return
	}
	// sources：**只返回本人自有源**。
	//
	// 曾经这里用 SourcesForUser(&uid) 返回「本人源 + 全部全局源」，本意是让用户
	// 看到自己能用到哪些渠道。这是越权泄露：全局源是管理员后台建的（user_id IS NULL），
	// 里面带着上游 base_url、真实模型名、model_map、model_aliases 等后台核心配置，
	// 普通用户打开「我的 API 源」就能看到管理端的整套渠道清单。
	// 而且前端对全局源没有任何可操作项（编辑/测试/删除都会因归属校验失败），
	// 说明它们本就不该出现在这个页面。宁可少给，不可多给。
	rows := s.App.OwnSources(&uid)
	out := make([]map[string]any, 0, len(rows))
	for _, src := range rows {
		out = append(out, map[string]any{
			"id":            appInt(src, "id"),
			"name":          strOf(src, "name"),
			"base_url":      strOf(src, "base_url"),
			"protocol":      strOf(src, "protocol"),
			"models":        strOf(src, "models"),
			"vision_models": strOf(src, "vision_models"),
			"model_map":     strOf(src, "model_map"),
			"model_aliases": strOf(src, "model_aliases"),
			"tier":          appInt(src, "tier"),
			"status":        appInt(src, "status"),
			"priority":      appInt(src, "priority"),
			"is_own":        intOfAny(src, "user_id") == uid,
			// 反代判定由后端单一来源给出，前端不再镜像协议表。
			// 必须真的返回：前端过滤器写的是 `!s.is_relay`，字段缺失时
			// undefined 恒为假值 → 过滤等于没生效，反代源照样列出。
			"is_relay": app.RelayProtocols()[strOf(src, "protocol")],
		})
	}
	apiOK(w, map[string]any{"sources": out})
}

// userSourceManage 用户自有源的增删改
func (s *Server) userSourceManage(w http.ResponseWriter, r *http.Request, route string, sess *session, user map[string]any) {
	uid := appInt(user, "id")
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}

	switch route {
	case "source_save":
		// 反代协议需要管理员逐用户开通（users.relay_enabled）。
		//
		// 为什么在这里拦：反代渠道意味着本站代为托管用户的上游账号凭据
		// （Trae/WorkBuddy 等），并代其登录/签到/查积分——比普通 API 源重得多。
		// 需求明确「先只能由管理员开通，后续做成付费功能」，所以入口必须先卡住。
		//
		// 判定收口在 app.UserCanCreateRelaySource（见 grantbridge.go）：
		// 以后改成「查订单/套餐」只需改那一个函数，这里不用动。
		if proto := strings.ToLower(strings.TrimSpace(strOf(body, "protocol"))); app.RelayProtocols()[proto] {
			// 按**具体渠道**校验（2026-11-26）：管理员可以只授权 Trae、
			// 不授权 WorkBuddy（各渠道的上游账号成本与风控强度差异很大）。
			if !s.App.UserCanCreateRelayProtocol(uid, proto) {
				apiErr(w, "当前账号未开通该反代渠道的创建权限，请联系管理员", 403)
				return
			}
		}
		keysIn, _ := body["keys"].([]any)
		keys := make([]app.SourceKeyInput, 0, len(keysIn))
		for _, k := range keysIn {
			km, ok := k.(map[string]any)
			if !ok {
				continue
			}
			keys = append(keys, app.SourceKeyInput{
				ID:      appInt(km, "id"),
				Note:    strOf(km, "note"),
				Value:   strOf(km, "key_value"),
				Enabled: boolToIntVal(km["enabled"]),
			})
		}
		models := toStringList(body["models"])
		vision := toStringList(body["vision_models"])
		modelMap := toStringMap(body["model_map"])
		modelAliases := toStringMap(body["model_aliases"])
		headers := toStringMap(body["extra_headers"])

		res := s.App.SaveUserSource(app.SaveSourceInput{
			ID:           appInt(body, "id"),
			UserID:       uid,
			Name:         strOf(body, "name"),
			BaseURL:      strOf(body, "base_url"),
			Protocol:     strOf(body, "protocol"),
			BalanceURL:   strOf(body, "balance_url"),
			Priority:     appInt(body, "priority"),
			Status:       boolToIntVal(body["status"]),
			UseProxy:     boolToIntVal(body["use_proxy"]),
			Models:       models,
			VisionModels: vision,
			ModelMap:     modelMap,
			ModelAliases: modelAliases,
			ExtraHeaders: headers,
			RateLimit:    strOf(body, "rate_limit_codes"),
			Keys:         keys,
			// 用户端表单没有会话粘性/密钥独占控件：必须保持库里原值，
			// 不能让结构体零值（0=强制关闭）覆盖「跟随全局」。
			PreserveFeatureFlags: true,
		})
		if res.Err != "" {
			apiErr(w, res.Err, 400)
			return
		}
		// 别名撞车这类提醒：保存成功但别名不会生效，必须让用户看到
		out := map[string]any{"id": res.ID}
		if len(res.Warnings) > 0 {
			out["warnings"] = res.Warnings
		}
		apiOK(w, out)

	case "source_toggle":
		msg := s.App.ToggleUserSource(appInt(body, "id"), uid, boolToIntVal(body["status"]))
		if msg != "" {
			apiErr(w, msg, 404)
			return
		}
		apiOK(w, map[string]any{})

	case "source_delete":
		msg := s.App.DeleteUserSource(appInt(body, "id"), uid)
		if msg != "" {
			apiErr(w, msg, 404)
			return
		}
		apiOK(w, map[string]any{})
	}
}

// toStringList 任意数组 → []string
func toStringList(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return []string{}
	}
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// toStringMap 任意对象或 JSON 文本 → map[string]string
func toStringMap(v any) map[string]string {
	out := map[string]string{}
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if s, ok := val.(string); ok {
				out[k] = s
			}
		}
	case string:
		var m map[string]any
		if json.Unmarshal([]byte(x), &m) == nil {
			for k, val := range m {
				if s, ok := val.(string); ok {
					out[k] = s
				}
			}
		}
	}
	return out
}
