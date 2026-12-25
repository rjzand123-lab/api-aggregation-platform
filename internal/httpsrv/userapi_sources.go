// 本文件由 userapi.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"strings"

	"aiapigo/internal/app"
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
	// 详细决策记录已移入知识库与提交说明。
	rows := s.App.OwnSources(&uid)
	out := make([]map[string]any, 0, len(rows))
	// 反代账号状态（积分缓存/签到）一次查全，按 [source_id][account_key] 取
	states := s.App.RelayStateAll()
	for _, src := range rows {
		sid := appInt(src, "id")
		proto := strOf(src, "protocol")
		isRelay := app.RelayProtocols()[proto]
		// 列表/查看只下发脱敏掩码；编辑弹窗需要原文时调用 source_keys_reveal。
		keys := s.sourceKeys(sid, proto, isRelay, src, states)
		for _, k := range keys {
			k["key_value"] = app.ContribKeyMask(strOf(k, "key_value"))
		}
		out = append(out, map[string]any{
			"id":            sid,
			"name":          strOf(src, "name"),
			"base_url":      strOf(src, "base_url"),
			"protocol":      proto,
			"models":        strOf(src, "models"),
			"vision_models": strOf(src, "vision_models"),
			"model_map":     strOf(src, "model_map"),
			"model_aliases": strOf(src, "model_aliases"),
			"alipay_json":   strOf(src, "alipay_json"),
			"keys":          keys,
			"model_meta":    s.sourceModelMeta(sid),
			"tier":          appInt(src, "tier"),
			"status":        appInt(src, "status"),
			"priority":      appInt(src, "priority"),
			"is_own":        intOfAny(src, "user_id") == uid,
			// 反代判定由后端单一来源给出，前端不再镜像协议表。
			// 必须真的返回：前端过滤器写的是 `!s.is_relay`，字段缺失时
			// undefined 恒为假值 → 过滤等于没生效，反代源照样列出。
			"is_relay": isRelay,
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
		// 详细决策记录已移入知识库与提交说明。
		if proto := strings.ToLower(strings.TrimSpace(strOf(body, "protocol"))); app.RelayProtocols()[proto] {
			// 按**具体渠道**校验（2026-11-26）：管理员可以只授权 Trae、
			// 不授权 WorkBuddy（各渠道的上游账号成本与风控强度差异很大）。
			if !s.App.UserCanCreateRelayProtocol(uid, proto) {
				apiErr(w, "当前账号未开通该反代渠道的创建权限，请联系管理员", 403)
				return
			}
		}
		// 字段映射、默认值与钳负见 sourceinput.go 的 parseSourceInput（管理端共用同一份）。
		// 用户端没有会话粘性/密钥独占控件：那边由 PreserveFeatureFlags 让写库层保持库中原值。
		res := s.App.SaveUserSource(parseSourceInput(body, uid, sourceInputOpts{}))
		if res.Err != "" {
			apiErr(w, res.Err, 400)
			return
		}
		apiSourceSaved(w, res)

	case "source_toggle":
		msg := s.App.ToggleUserSource(appInt(body, "id"), uid, app.BoolToIntVal(body["status"]))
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

	case "source_keys_reveal":
		// 仅本人自有源：列表只下发脱敏掩码，编辑弹窗按需取原文（保存仍加密入库）
		sid := appInt(body, "source_id")
		if sid <= 0 {
			apiErr(w, "请指定源", 400)
			return
		}
		row, err := s.App.DB.QueryRow("SELECT user_id FROM api_sources WHERE id = ?", sid)
		if err != nil || row == nil || intOfAny(row, "user_id") != uid {
			apiErr(w, "源不存在", 404)
			return
		}
		secrets, msg := s.App.SourceKeySecrets(sid)
		if msg != "" {
			apiErr(w, msg, 500)
			return
		}
		keys := make([]map[string]any, 0, len(secrets))
		for _, sec := range secrets {
			keys = append(keys, map[string]any{"id": sec.ID, "key_value": sec.Plain})
		}
		apiOK(w, map[string]any{"keys": keys})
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
