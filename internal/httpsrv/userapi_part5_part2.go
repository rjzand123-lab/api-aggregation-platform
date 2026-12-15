// 本文件由 userapi_part5.go 按职责拆分而来（原文件超 200 行硬上限）。
// 豁免：220 行（200 目标线之上，240 死线之下）。原因：key_toggle / key_compat_set / key_delete / key_tiers_update 四个分支同属「用户改自己 client_keys 行」这一件事：每个分支都要先做同一段归属校验（SELECT id FROM client_keys WHERE id=? AND user_id=?）再改库再 CacheClear("keys")；拆开就要把这条校验与缓存失效规则复制或一路传参。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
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
		p := app.OrDefault(strOf(body, "value"), "chat")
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
	payload, errMsg := parseCompatPrefs(strOf(body, "mode"), body["fields"])
	if errMsg != "" {
		apiErr(w, errMsg, 400)
		return
	}
	mode := strOf(payload, "mode")
	fields, _ := payload["fields"].(map[string]string)
	if _, _, err := s.App.DB.Exec("UPDATE client_keys SET compat_json = ? WHERE id = ?", compatPrefsJSON(payload), keyID); err != nil {
		// 对外固定文案，驱动原文只进日志（见 serverErr 注释）
		serverErr(w, r, "user_key_compat", "保存失败，请稍后重试", err)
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

	body, _ := decodeJSONBody(r)
	keyID := appInt(body, "id")
	row, err := s.App.DB.QueryRow("SELECT id, key_tiers, key_type, tier_locked, grant_exhaust_action, billing_mode, auto_order FROM client_keys WHERE id = ? AND user_id = ?", keyID, uid)
	if err != nil || row == nil {
		apiErr(w, "密钥不存在", 404)
		return
	}
	curMask := appInt(row, "key_tiers")
	// key_tiers 缺省时保持原值：本路由也承担只翻转锁定开关的请求，
	// 按 appInt 缺省取 0 会清空档位，表现为密钥突然调不了任何模型。
	newMask := curMask
	if v, ok := body["key_tiers"]; ok && v != nil {
		newMask = appInt(body, "key_tiers")
	}
	// 档位不再按账号上限裁剪（2026-11-27）：超出等级的部分按跨档倍率加价，
	// 与管理端改档位口径一致。裁剪会把用户刚选的高级悄悄压回初级。
	if newMask&^15 != 0 {
		apiErr(w, "档位取值非法", 400)
		return
	}
	// 单档位收敛：一把密钥只属于一个档位，多档位取最高的一档。
	newMask = app.SingleTierMask(newMask)
	// key_type 一律由掩码推导，不接受客户端指定（曾经客户端可传值提权）。
	keyType := app.KeyTypeFromMask(newMask)
	// 档位锁定开关：不传保持原值；1=严格按 key_tiers，0=跟随等级与额外额度。
	tierLocked := appInt(row, "tier_locked")
	if v, ok := body["tier_locked"]; ok && v != nil {
		tierLocked = appInt(body, "tier_locked")
		if tierLocked != 0 {
			tierLocked = 1
		}
	}
	// 额度包用尽后的行为：不传保持原值；0=用完即停，1=继续扣余额。
	exhaust := appInt(row, "grant_exhaust_action")
	if v, ok := body["grant_exhaust_action"]; ok && v != nil {
		exhaust = appInt(body, "grant_exhaust_action")
		if exhaust != 1 {
			exhaust = 0
		}
	}
		// 计费方式（2026-12-08）：不传则保持原值，传了才钳位写入。
	//
	// 为什么不传就用默认值：本路由同时承担「只翻转锁定开关」的请求，
	// 缺省写 0 会把用户已经选好的「按量付费」悄悄改回「自动」。
	billingMode := app.BillingModeOf(row)
	if v, ok := body["billing_mode"]; ok && v != nil {
		billingMode = app.ClampBillingMode(appInt(body, "billing_mode"))
	}
	// 自动模式的三段顺序（购买包/按量付费/免费额度）：不传保持原值。
	// 传了就收敛成恰好三段（脏值只丢未知词，不会让某一段不可达）。
	autoOrder := app.AutoOrderOf(row)
	if v, ok := body["auto_order"]; ok && v != nil {
		autoOrder = app.AutoOrderOf(map[string]any{"auto_order": v})
	}
	s.App.DB.Exec("UPDATE client_keys SET key_tiers = ?, key_type = ?, tier_locked = ?, grant_exhaust_action = ?, billing_mode = ?, auto_order = ? WHERE id = ?",
		newMask, keyType, tierLocked, exhaust, billingMode, app.JoinAutoOrder(autoOrder), keyID)
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{
		"key_tiers": newMask, "key_type": keyType, "tier_locked": tierLocked,
		"grant_exhaust_action": exhaust, "billing_mode": billingMode,
		"auto_order":          app.JoinAutoOrder(autoOrder),
	})
}
