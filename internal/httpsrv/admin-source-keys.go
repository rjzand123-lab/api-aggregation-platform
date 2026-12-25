// 上游密钥/反代账号启停的后台接口：source_key_list / source_key_toggle / source_keys_toggle_all。
// 与客户端密钥 key_toggle（client_keys）区分：本文件是上游 source_keys，两者 id 空间不同。
package httpsrv

import (
	"net/http"
)

// adminSourceKeyManage 三个密钥管理路由的统一入口
//
// 合并成一个函数是为了让路由表只多一个 case——
// 分发 switch 已经很长，每个新功能各占一个 case 会持续膨胀。
func (s *Server) adminSourceKeyManage(w http.ResponseWriter, r *http.Request, route string) {
	switch route {
	case "source_key_list":
		s.adminSourceKeyList(w, r)
	case "source_key_toggle":
		s.adminSourceKeyToggle(w, r)
	case "source_keys_toggle_all":
		s.adminSourceKeysToggleAll(w, r)
	case "source_keys_reveal":
		s.adminSourceKeysReveal(w, r)
	default:
		apiErr(w, "未知接口", 404)
	}
}

// adminSourceKeyList 列出某源全部密钥（含已禁用的）；只回状态与统计，不返回明文。
func (s *Server) adminSourceKeyList(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	sourceID := appInt(body, "source_id")
	if sourceID <= 0 {
		apiErr(w, "请指定源", 400)
		return
	}
	keys := s.adminSourceKeyRows(sourceID)
	onN := 0
	for _, k := range keys {
		if intOfAny(k, "enabled") == 1 {
			onN++
		}
	}
	apiOK(w, map[string]any{
		"keys":    keys,
		"total":   len(keys),
		"enabled": onN,
		"off":     len(keys) - onN,
	})
}

// adminSourceKeyRows 管理端密钥列表投影：只返回状态、账号标识与阶段 3 限额字段，
// 绝不返回 key_value（明文或密文都不下发）。
func (s *Server) adminSourceKeyRows(sourceID int) []map[string]any {
	rows := s.App.SourceKeysWithLimits(sourceID)
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		lim := s.App.SourceAccountLimits(r)
		out = append(out, map[string]any{
			"id":               appInt(r, "id"),
			"source_id":        appInt(r, "source_id"),
			"note":             strOf(r, "note"),
			"enabled":          appInt(r, "enabled"),
			"account_key":      strOf(r, "account_key"),
			"weight":           lim.Weight,
			"max_concurrency":  intPtrAny(lim.MaxConcurrency),
			"rpm_limit":        intPtrAny(lim.RPMLimit),
			"tpm_limit":        intPtrAny(lim.TPMLimit),
			"expires_at":       strPtrAny(lim.ExpiresAt),
			"status_reason":    lim.StatusReason,
			"request_count":    appInt(r, "request_count"),
			"success_count":    appInt(r, "success_count"),
			"fail_count":       appInt(r, "fail_count"),
			"consecutive_fail": appInt(r, "consecutive_fail"),
			"shared":           appInt(r, "shared") == 1,
			"last_used":        nullableStrValue(r, "last_used"),
			"created_at":       strOf(r, "created_at"),
		})
	}
	return out
}

// adminSourceKeysReveal 编辑弹窗专用：返回某源各密钥的解密原文（仅编辑时取用）。
// 列表/查看接口只下发脱敏掩码；本接口只返回 id 与 key_value，由前端按 id 合并回编辑行。
func (s *Server) adminSourceKeysReveal(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	sourceID := appInt(body, "source_id")
	if sourceID <= 0 {
		apiErr(w, "请指定源", 400)
		return
	}
	secrets, msg := s.App.SourceKeySecrets(sourceID)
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

// adminSourceKeyToggle 启用/禁用单把上游密钥（body: { id, enabled }）。
// enabled 必须显式传布尔，不接受缺省取反（并发/重放会得到不可预期结果）。
func (s *Server) adminSourceKeyToggle(w http.ResponseWriter, r *http.Request) {
	s.adminSourceKeyToggleOwner(w, r, 0)
}

// sourceKeyToggleForUser 用户端启停自己源下的账号（按 ownerUID 校验归属）。
func (s *Server) sourceKeyToggleForUser(w http.ResponseWriter, r *http.Request, uid int) {
	s.adminSourceKeyToggleOwner(w, r, uid)
}

// adminSourceKeyToggleOwner 启停单把凭据。ownerUID>0 时只允许操作本人源的账号。
func (s *Server) adminSourceKeyToggleOwner(w http.ResponseWriter, r *http.Request, ownerUID int) {
	body, _ := decodeJSONBody(r)
	id := appInt(body, "id")
	if id <= 0 {
		apiErr(w, "请指定密钥", 400)
		return
	}
	v, ok := body["enabled"].(bool)
	if !ok {
		apiErr(w, "enabled 必须显式传 true/false", 400)
		return
	}
	if ownerUID > 0 {
		row, err := s.App.DB.QueryRow("SELECT source_id FROM source_keys WHERE id = ?", id)
		if err != nil || row == nil {
			msg, code := relayErrNotFound()
			apiErr(w, msg, code)
			return
		}
		if _, ok := s.relaySourceFor(appInt(row, "source_id"), ownerUID); !ok {
			msg, code := relayErrNotFound()
			apiErr(w, msg, code)
			return
		}
	}
	n, err := s.App.SetSourceKeyEnabled(id, v)
	if err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	apiOK(w, map[string]any{"id": id, "enabled": v, "changed": n})
}

// adminSourceKeysToggleAll 一键启停某源下全部密钥（body: { source_id, enabled }）。
func (s *Server) adminSourceKeysToggleAll(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	sourceID := appInt(body, "source_id")
	if sourceID <= 0 {
		apiErr(w, "请指定源", 400)
		return
	}
	v, ok := body["enabled"].(bool)
	if !ok {
		apiErr(w, "enabled 必须显式传 true/false", 400)
		return
	}
	n, err := s.App.SetSourceKeysEnabledBySource(sourceID, v)
	if err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	apiOK(w, map[string]any{"source_id": sourceID, "enabled": v, "changed": n})
}
