// 本文件由 userapi_part5.go 按职责拆分而来（原文件超 200 行硬上限）。
// 豁免：220 行（200 目标线之上，240 死线之下）。原因：key_toggle / key_compat_set / key_delete / key_tiers_update 四个分支同属「用户改自己 client_keys 行」这一件事：每个分支都要先做同一段归属校验（SELECT id FROM client_keys WHERE id=? AND user_id=?）再改库再 CacheClear("keys")；拆开就要把这条校验与缓存失效规则复制或一路传参。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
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
	// key_tiers 缺省时保持原值，**不能**当成 0。
	//
	// 为什么必须特判：本路由现在也承担「只翻转档位锁定开关」的请求
	// （密钥列表行内的「锁定/解锁」按钮），那种请求不携带档位。
	// 若按 appInt 的缺省语义取 0，就会把密钥的档位全部清空——
	// 表现为「点了一下锁定，密钥突然什么模型都调不了」，且没有任何报错。
	newMask := curMask
	if v, ok := body["key_tiers"]; ok && v != nil {
		newMask = appInt(body, "key_tiers")
	}
	// **2026-12-04：档位按「等级 | 有效额度包」裁剪**，与建密钥口径一致。
	//
	// 上限必须用 EffectiveUserTierMaskFor 而不是 UserAllowedTierMask：
	// 高级量包（tier_mask=8）靠它才能被勾进密钥。
	//
	// 裁剪而不是报错：与建密钥保持一致，且存量密钥（掩码含高档位的）
	// 用户下次修改时会被自动纠正，而不是卡住无法操作。
	//
	// 注意：必须与 resolveKeyCreatePerms 用同一个函数，否则两条路径
	// 的上限不一致 —— 用户可以在建密钥时被裁，再通过本接口改回去。
	newMask &= s.App.EffectiveUserTierMaskFor(uid, appInt(user, "level"))
	if newMask&^15 != 0 {
		apiErr(w, "档位取值非法", 400)
		return
	}
	// 单档位收敛（2026-12-04）：一把密钥只属于一个档位，多档位取最高的一档。
	// 必须放在裁剪之后：先按用户可用上限裁掉他买不起的档位，再收敛成单档，
	// 否则「勾了最高但没额度」的用户会得到最高档掩码而实际调不动。
	newMask = app.SingleTierMask(newMask)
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
	} else if curType := app.IntPtrOf(row, "key_type"); curType != nil && *curType == app.KEYTypeRelay {
		keyType = app.KEYTypeRelay
	}
	// 档位锁定开关（2026-11-26）：不传则保持原值，传了按 0/1 写入。
	//
	// 语义见 internal/app/tiers.go 的 keyTierLocked：
	//   locked=1 → 该密钥严格按 key_tiers（用户主动限制，比如「免费专用」）
	//   locked=0 → 跟随用户等级+额外额度（默认，额度一发即生效）
	tierLocked := appInt(row, "tier_locked")
	if v, ok := body["tier_locked"]; ok && v != nil {
		tierLocked = appInt(body, "tier_locked")
		if tierLocked != 0 {
			tierLocked = 1
		}
	}
	// 额度包用尽后的行为（2026-12-05 方案 A）：不传则保持原值。
	//
	//	0 → stop    用完即停（默认）
	//	1 → balance 继续扣余额
	//
	// 只在 0/1 之间归一，其它值一律按 0（停）：方向偏「不花钱」，
	// 见 migrate_keyprefs.go 的字段说明。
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
