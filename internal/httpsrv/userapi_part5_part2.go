// 本文件由 userapi_part5.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"encoding/json"
	"net/http"
	"strings"
)

// userKeysKeyToggle key_toggle 路由分支（从 userKeys 拆出）
func (s *Server) userKeysKeyToggle(w http.ResponseWriter, r *http.Request, route string, sess *session, user map[string]any) {
	uid := appInt(user, "id")

	body, _ := decodeJSONBody(r)
	keyID := appInt(body, "id")
	if keyID <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	// 归属校验：只能操作自己的密钥
	row, err := s.App.DB.QueryRow("SELECT id FROM client_keys WHERE id = ? AND user_id = ?", keyID, uid)
	if err != nil || row == nil {
		apiErr(w, "密钥不存在", 404)
		return
	}
	var col string
	var val any
	switch route {
	case "key_toggle":
		col, val = "enabled", appInt(body, "enabled")
	case "key_ds_toggle":
		col, val = "ds_opt", appInt(body, "value")
	case "key_rep_toggle":
		col, val = "rep_detect", appInt(body, "value")
	case "key_prefer_toggle":
		p := defaultStr(strOf(body, "value"), "chat")
		if p != "chat" && p != "coding" {
			apiErr(w, "prefer 取值必须是 chat 或 coding", 400)
			return
		}
		col, val = "prefer", p
	}
	s.App.DB.Exec("UPDATE client_keys SET "+col+" = ? WHERE id = ?", val, keyID)
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{})
}

// userKeysKeyCompatSet key_compat_set 路由分支（从 userKeys 拆出）
func (s *Server) userKeysKeyCompatSet(w http.ResponseWriter, r *http.Request, sess *session, user map[string]any) {
	uid := appInt(user, "id")

	// 设置密钥的字段兼容策略
	//
	// 背景：上游不支持某字段（如思考控制）时，网关要么报错、要么转换、
	// 要么舍弃。到底选哪个由管理员/用户在密钥上决定，不能悄悄替用户决定
	// ——静默舍弃会让客户端拿到与预期相反的结果（要关思考却拿到思考结果）。
	body, _ := decodeJSONBody(r)
	keyID := appInt(body, "id")
	if keyID <= 0 {
		apiErr(w, "参数错误：缺少密钥 ID", 400)
		return
	}
	// 归属校验：只能改自己的密钥
	row, err := s.App.DB.QueryRow("SELECT id FROM client_keys WHERE id = ? AND user_id = ?", keyID, uid)
	if err != nil || row == nil {
		apiErr(w, "密钥不存在", 404)
		return
	}
	mode := strings.ToLower(strings.TrimSpace(strOf(body, "mode")))
	if !validCompatMode(mode) {
		apiErr(w, "mode 取值必须是 passthrough / convert_only / ensure", 400)
		return
	}
	// fields：逐字段覆盖，形如 {"thinking":"drop"}
	fields := map[string]string{}
	if raw, ok := body["fields"].(map[string]any); ok {
		for k, v := range raw {
			sv, _ := v.(string)
			sv = strings.ToLower(strings.TrimSpace(sv))
			if sv == "" {
				continue
			}
			if !validCompatMode(sv) {
				apiErr(w, "字段 "+k+" 的策略取值必须是 passthrough / convert_only / ensure", 400)
				return
			}
			fields[strings.ToLower(strings.TrimSpace(k))] = sv
		}
	}
	payload := map[string]any{"mode": mode, "fields": fields}
	raw, _ := json.Marshal(payload)
	if _, _, err := s.App.DB.Exec("UPDATE client_keys SET compat_json = ? WHERE id = ?", string(raw), keyID); err != nil {
		apiErr(w, "保存失败："+err.Error(), 500)
		return
	}
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{"mode": mode, "fields": fields})
}

// userKeysKeyDelete key_delete 路由分支（从 userKeys 拆出）
func (s *Server) userKeysKeyDelete(w http.ResponseWriter, r *http.Request, sess *session, user map[string]any) {
	uid := appInt(user, "id")

	body, _ := decodeJSONBody(r)
	keyID := appInt(body, "id")
	affected, _, err := s.App.DB.Exec("DELETE FROM client_keys WHERE id = ? AND user_id = ?", keyID, uid)
	if err != nil || affected == 0 {
		apiErr(w, "密钥不存在或无权删除", 404)
		return
	}
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{})
}

// userKeysKeyTiersUpdate key_tiers_update 路由分支（从 userKeys 拆出）
func (s *Server) userKeysKeyTiersUpdate(w http.ResponseWriter, r *http.Request, sess *session, user map[string]any) {
	uid := appInt(user, "id")
	level := appInt(user, "level")

	body, _ := decodeJSONBody(r)
	keyID := appInt(body, "id")
	newMask := appInt(body, "key_tiers")
	row, err := s.App.DB.QueryRow("SELECT id, key_tiers, key_type FROM client_keys WHERE id = ? AND user_id = ?", keyID, uid)
	if err != nil || row == nil {
		apiErr(w, "密钥不存在", 404)
		return
	}
	curMask := appInt(row, "key_tiers")
	allowed := s.App.EffectiveUserTierMaskFor(uid, level)
	// 允许保留历史已授过、按新规则超出等级的位，只禁止新增越权档位
	if (newMask &^ (allowed | curMask)) != 0 {
		apiErr(w, "所选档位超出你的等级权限", 403)
		return
	}
	keyType := app.KeyTypeFromMask(newMask)
	// 反代标记的增删由前端显式控制：
	//   - 传了 key_type=6 → 设为反代
	//   - 传了 key_type 且非 6 → 取消反代（按掩码推导普通类型）
	//   - 没传 key_type → 保持原状（原为反代则仍是反代）
	//
	// 此前无条件「原为反代就保持 6」，导致用户端取消反代勾选永远不生效，
	// 只能找管理员在管理端改。
	//
	// 安全要点：**不能直接采信客户端传的 key_type**。曾经这里写的是
	//     keyType = appInt(body, "key_type")
	// 即任意值原样入库——用户传 key_type=5 就把自己的密钥提成全权限
	// （SourceAllowedFor 对 5 全放行，连档位限制都绕过）。
	// 现在只接受两种输入：6（反代）或「非 6 的任意值」→ 一律按掩码重新推导，
	// 客户端无权指定 5 这种高权限类型。
	if v, ok := body["key_type"]; ok && v != nil {
		if appInt(body, "key_type") == app.KEYTypeRelay {
			if !s.App.UserRelayAllowed(uid) {
				apiErr(w, "当前等级不能使用反代渠道", 403)
				return
			}
			keyType = app.KEYTypeRelay
		}
		// 非 6：保持上面按掩码推导的结果，忽略客户端给的具体值
	} else if curType := nullableInt(row, "key_type"); curType != nil && *curType == app.KEYTypeRelay {
		keyType = app.KEYTypeRelay
	}
	s.App.DB.Exec("UPDATE client_keys SET key_tiers = ?, key_type = ? WHERE id = ?", newMask, keyType, keyID)
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{"key_tiers": newMask, "key_type": keyType})
}
