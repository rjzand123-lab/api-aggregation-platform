// 管理端 API 源列表与单条操作：列表、启停、删除、克隆。
//
// 从 adminsources.go 拆出（原文件 701 行、原 adminSources 函数 268 行，均超硬上限）。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// adminSourcesList 源列表（管理端全量，含反代状态与密钥数）
func (s *Server) adminSourcesList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.App.DB.Query(
		`SELECT s.id, s.user_id, s.name, s.base_url, s.protocol, s.tier, s.status,
		        s.priority, s.models, s.vision_models, s.model_map, s.model_aliases, s.extra_headers, s.alipay_json,
		        s.use_proxy, s.rate_limit_codes, s.thinking_mode, s.context_budget_chars,
		        s.quota_exhausted_codes, s.quota_reset_keywords, s.quota_reset_hour,
		        s.quota_exhausted_until, s.session_affinity, s.key_exclusive,
		        s.credits_pkg_show, s.credits_pkg_hide_used,
		        s.request_count, s.success_count, s.fail_count, s.cooldown_until,
		        s.cooldown_reason, s.last_used, s.created_at, u.username owner_name,
		        s.provider_id, s.weight, s.connect_timeout_ms, s.max_conns,
		        s.status_reason, s.disabled_at, s.model_map_capability,
		        p.code provider_code, p.name provider_name,
		        s.token_chars_ratio, s.context_mode
		 FROM api_sources s LEFT JOIN users u ON u.id = s.user_id
		 LEFT JOIN providers p ON p.id = s.provider_id
		 ORDER BY s.status DESC, s.priority ASC, s.id ASC`)
	if err != nil {
		apiErr(w, "查询失败", 500)
		return
	}
	list := make([]map[string]any, 0, len(rows))
	// 反代账号状态（积分缓存）只查一次，按 [source_id][account_key] 取
	states := s.App.RelayStateAll()
	for _, row := range rows {
		sid := appInt(row, "id")
		// 密钥数量（不返回密钥明文）
		keyCount := 0
		if kr, err := s.App.DB.QueryRow(
			"SELECT COUNT(*) c FROM source_keys WHERE source_id = ?", sid); err == nil {
			keyCount = intOfAny(kr, "c")
		}
		protocol := strOf(row, "protocol")
		isRelay := app.RelayProtocols()[protocol]
		relayName := ""
		if isRelay {
			for _, m := range relayProtocols {
				if m.ID == protocol {
					relayName = m.Name
					break
				}
			}
			if relayName == "" {
				relayName = protocol
			}
		}
		item := map[string]any{
			"id":                   sid,
			"user_id":              app.IntPtrOf(row, "user_id"),
			"owner_name":           strOf(row, "owner_name"),
			"name":                 strOf(row, "name"),
			"base_url":             strOf(row, "base_url"),
			"protocol":             strOf(row, "protocol"),
			"tier":                 appInt(row, "tier"),
			"status":               appInt(row, "status"),
			"priority":             appInt(row, "priority"),
			"models":               strOf(row, "models"),
			"vision_models":        strOf(row, "vision_models"),
			"model_map":            strOf(row, "model_map"),
			"model_aliases":        strOf(row, "model_aliases"),
			"extra_headers":        strOf(row, "extra_headers"),
			"alipay_json":          strOf(row, "alipay_json"),
			"use_proxy":            appInt(row, "use_proxy"),
			"rate_limit_codes":     strOf(row, "rate_limit_codes"),
			"thinking_mode":        appInt(row, "thinking_mode"),
			"context_budget_chars": appInt(row, "context_budget_chars"),
			// 上下文预算量尺参数：token_chars_ratio（NULL=按字符估算）与 context_mode（NULL=跟随全局）。
			"token_chars_ratio":     nullableFloatValue(row, "token_chars_ratio"),
			"context_mode":          app.IntPtrOf(row, "context_mode"),
			"ratio_measured":        s.App.MeasuredCharsPerToken(sid),
			"quota_exhausted_codes": strOf(row, "quota_exhausted_codes"),
			"quota_reset_keywords":  strOf(row, "quota_reset_keywords"),
			"quota_reset_hour":      appInt(row, "quota_reset_hour"),
			"quota_exhausted_until": nullableStrValue(row, "quota_exhausted_until"),
			// 会话粘性 / 密钥独占（第14条）：三态 -1跟随全局 / 0关 / 1开
			"session_affinity": appInt(row, "session_affinity"),
			"key_exclusive":    appInt(row, "key_exclusive"),
			// 额度包显示开关（2026-11-26）：渠道级查看偏好，弹窗账号行据此过滤
			"credits_pkg_show":      appInt(row, "credits_pkg_show"),
			"credits_pkg_hide_used": appInt(row, "credits_pkg_hide_used"),
			"request_count":         appInt(row, "request_count"),
			"success_count":         appInt(row, "success_count"),
			"fail_count":            appInt(row, "fail_count"),
			"cooldown_until":        nullableStrValue(row, "cooldown_until"),
			"cooldown_reason":       strOf(row, "cooldown_reason"),
			"last_used":             nullableStrValue(row, "last_used"),
			"created_at":            strOf(row, "created_at"),
			"key_count":             keyCount,
			// 凭据明细：编辑弹窗要靠它回填「账号凭据」区。
			// 缺这一项时弹窗只剩一行空白输入框，管理员会以为密钥丢了。
			"keys": s.adminSourceKeysForList(sid, protocol, isRelay, row, states),
			// 模型标签：倍率/思考档位/能力，编辑时回填勾选与徽标
			"model_meta": s.sourceModelMeta(sid),
			// 反代判定由后端单一来源给出（app.RelayProtocols），前端不再镜像协议表
			"is_relay":   isRelay,
			"relay_name": relayName,
			// 阶段 3 渠道扩展列与模型绑定摘要
			"provider_id":          appInt(row, "provider_id"),
			"provider_code":        strOf(row, "provider_code"),
			"provider_name":        strOf(row, "provider_name"),
			"weight":               appInt(row, "weight"),
			"connect_timeout_ms":   appInt(row, "connect_timeout_ms"),
			"max_conns":            appInt(row, "max_conns"),
			"status_reason":        strOf(row, "status_reason"),
			"disabled_at":          nullableStrValue(row, "disabled_at"),
			"model_map_capability": strOf(row, "model_map_capability"),
			"model_bindings":       s.App.ChannelModelBindings(sid),
		}
		// 反代源附带与 relay_sources 同形状的投影字段，复用 relaySourceItem。
		if isRelay {
			// 合并投影前保留 sourceKeys 的完整凭据（relaySourceItem 的 keys 不含 key_value）。
			fullKeys := item["keys"]
			// models 保持 JSON 字符串形态（relaySourceItem 返回数组，前端按字符串 JSON.parse）。
			fullModels := item["models"]
			for k, v := range s.relaySourceItem(row, states) {
				item[k] = v
			}
			item["keys"] = fullKeys
			item["models"] = fullModels
			// relaySourceItem 的 enabled 是布尔，本页其它列统一用 status(0/1)；
			// 两者并存会让前端两种判定口径打架，这里显式对齐。
			item["enabled"] = appInt(row, "status") == 1
		}
		list = append(list, item)
	}
	apiOK(w, map[string]any{"sources": list})
}

// adminSourcesToggle 源启停
func (s *Server) adminSourcesToggle(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	sid := appInt(body, "id")
	status := app.BoolToIntVal(body["status"])
	affected, _, err := s.App.DB.Exec("UPDATE api_sources SET status = ? WHERE id = ?", status, sid)
	if err != nil || affected == 0 {
		apiErr(w, "源不存在", 400)
		return
	}
	// 启停必须立即生效：清 sources + source_keys + auth 缓存
	s.App.CacheClear("sources")
	apiOK(w, map[string]any{"status": status})
}

// adminSourcesDelete 删除源
func (s *Server) adminSourcesDelete(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	sid := appInt(body, "id")
	s.App.DB.Exec("DELETE FROM source_keys WHERE source_id = ?", sid)
	affected, _, err := s.App.DB.Exec("DELETE FROM api_sources WHERE id = ?", sid)
	if err != nil || affected == 0 {
		apiErr(w, "源不存在", 400)
		return
	}
	s.App.CacheClear("sources")
	apiOK(w, map[string]any{})
}

// adminSourcesClone 克隆源
func (s *Server) adminSourcesClone(w http.ResponseWriter, r *http.Request) {
	// 克隆：同平台多 Key 主备的刚需。副本默认停用，避免与主源抢流量。
	body, _ := decodeJSONBody(r)
	sid := appInt(body, "id")
	row, err := s.App.DB.QueryRow("SELECT * FROM api_sources WHERE id = ?", sid)
	if err != nil || row == nil {
		apiErr(w, "源不存在", 400)
		return
	}
	_, lastID, err := s.App.DB.Exec(
		`INSERT INTO api_sources
				(user_id, name, base_url, protocol, api_key, balance_url, tier, models, vision_models,
				 model_map, model_aliases, extra_headers, use_proxy, rate_limit_codes, context_budget_chars,
				 thinking_mode, priority, status, provider_id, weight, connect_timeout_ms, max_conns,
				 model_map_capability)
			 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0,?,?,?,?,?)`,
		nullableIntAny(row["user_id"]),
		strOf(row, "name")+" 副本",
		strOf(row, "base_url"), strOf(row, "protocol"), strOf(row, "api_key"),
		strOf(row, "balance_url"), appInt(row, "tier"), strOf(row, "models"),
		strOf(row, "vision_models"), strOf(row, "model_map"), strOf(row, "model_aliases"),
		strOf(row, "extra_headers"),
		appInt(row, "use_proxy"), strOf(row, "rate_limit_codes"),
		appInt(row, "context_budget_chars"), appInt(row, "thinking_mode"),
		appInt(row, "priority"), appInt(row, "provider_id"), appInt(row, "weight"),
		appInt(row, "connect_timeout_ms"), appInt(row, "max_conns"),
		strOf(row, "model_map_capability"))
	if err != nil {
		apiErr(w, "克隆失败", 500)
		return
	}
	// 密钥一并复制（加密值原样搬运，无需解密）
	s.App.DB.Exec(
		`INSERT INTO source_keys (source_id, note, key_value, enabled, shared, account_key,
			 weight, max_concurrency, rpm_limit, tpm_limit, expires_at, status_reason)
			 SELECT ?, note, key_value, enabled, shared, account_key,
			 weight, max_concurrency, rpm_limit, tpm_limit, expires_at, status_reason
			 FROM source_keys WHERE source_id = ?`, lastID, sid)
	s.App.CacheClear("sources")
	apiOK(w, map[string]any{"id": int(lastID)})
}

// adminSourceKeysForList 管理端列表的密钥投影：明文脱敏为掩码，并补齐阶段 3 账号限额字段。
// 明文只留在服务端，接口与前端只见 key_value 掩码（app.ContribKeyMask）；
// 编辑弹窗需要原文时走 source_keys_reveal。
func (s *Server) adminSourceKeysForList(sid int, protocol string, relay bool, row map[string]any,
	states map[int]map[string]app.RelayState,
) []map[string]any {
	keys := s.sourceKeys(sid, protocol, relay, row, states)
	limits := make(map[int]map[string]any, len(keys))
	for _, kr := range s.App.SourceKeysWithLimits(sid) {
		limits[intOfAny(kr, "id")] = kr
	}
	for _, k := range keys {
		k["key_value"] = app.ContribKeyMask(strOf(k, "key_value"))
		lr := limits[intOfAny(k, "id")]
		lim := s.App.SourceAccountLimits(lr)
		if ak := strOf(lr, "account_key"); ak != "" {
			k["account_key"] = ak
		}
		k["weight"] = lim.Weight
		k["max_concurrency"] = intPtrAny(lim.MaxConcurrency)
		k["rpm_limit"] = intPtrAny(lim.RPMLimit)
		k["tpm_limit"] = intPtrAny(lim.TPMLimit)
		k["expires_at"] = strPtrAny(lim.ExpiresAt)
		k["status_reason"] = lim.StatusReason
	}
	return keys
}

// strPtrAny 可空字符串指针 → any（nil 保持 null）。
func strPtrAny(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}
