// 管理端密钥路由：密钥列表与各类增删改开关。
//
// 从 admincore.go 拆出（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

// adminKeys 密钥管理
func (s *Server) adminKeys(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "keys":
		rows, err := s.App.DB.Query(
			`SELECT k.id, k.user_id, k.name, k.key_type, k.key_tiers, k.tier_locked, k.enabled, k.ds_opt,
			        k.rep_detect, k.daily_limit, k.quota_limit, k.quota_used,
			        k.request_count, k.prefer, k.compat_json, k.created_at, u.username owner_name,
			        COALESCE(u.is_contributor, 0) owner_contributor
			 FROM client_keys k LEFT JOIN users u ON u.id = k.user_id
			 ORDER BY k.id DESC`)
		if err != nil {
			apiErr(w, "查询失败", 500)
			return
		}
		list := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			list = append(list, map[string]any{
				"id":            appInt(row, "id"),
				"user_id":       nullableIntValue(row, "user_id"),
				"owner_name":    strOf(row, "owner_name"),
				// 所属用户是否贡献者：前端据此把「专享」渲染成只读已勾。
				// 不下发的话管理端看不到该用户的专享档位。
				"owner_contributor": appInt(row, "owner_contributor"),
				"name":          strOf(row, "name"),
				"key_type":      nullableIntValue(row, "key_type"),
				"key_tiers":     appInt(row, "key_tiers"),
				// 档位锁定：1=严格按 key_tiers（自我限制），0=跟随用户等级+额度
				"tier_locked":   appInt(row, "tier_locked"),
				"enabled":       appInt(row, "enabled"),
				"ds_opt":        appInt(row, "ds_opt"),
				"rep_detect":    appInt(row, "rep_detect"),
				"daily_limit":   appInt(row, "daily_limit"),
				"quota_limit":   floatOfAny(row["quota_limit"]),
				"quota_used":    floatOfAny(row["quota_used"]),
				"request_count": appInt(row, "request_count"),
				"prefer":        strOf(row, "prefer"),
				"compat":        compatOfRow(row),
				"created_at":    strOf(row, "created_at"),
			})
		}
		apiOK(w, map[string]any{"keys": list})

	case "key_create":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		plain := "sk-" + randomHex(48)
		keyHash := app.HashKey(plain)
		name := defaultStr(strings.TrimSpace(strOf(body, "name")), "未命名密钥")
		// 档位掩码：只允许 bit0-3（初级/中级/高级/最高）。
		//
		// 档位不再按用户等级裁剪（2026-11-27）：超出等级的档位由跨档倍率
		// 加价（见 app/crosstier.go），与用户端建密钥口径一致。
		// 但非法位必须拒绝——见 key_type_update 处的同类校验。
		mask := appInt(body, "key_tiers")
		if mask == 0 {
			mask = 15
		}
		if mask&^15 != 0 {
			apiErr(w, "档位取值非法（只能是初级/中级/高级/最高）", 400)
			return
		}
		keyType := app.KeyTypeFromMask(mask)
		if v, ok := body["key_type"]; ok && v != nil {
			kt := appInt(body, "key_type")
			if kt < 0 || kt > app.KEYTypeRelay {
				apiErr(w, "密钥类型取值非法", 400)
				return
			}
			keyType = kt
		}
		var userID any
		if uid := appInt(body, "user_id"); uid > 0 {
			userID = uid
		}
		_, _, err = s.App.DB.Exec(
			`INSERT INTO client_keys (user_id, name, key_value, key_type, key_tiers, enabled,
			        ds_opt, rep_detect, daily_limit, prefer)
			 VALUES (?,?,?,?,?,1,?,?,?,?)`,
			userID, name, keyHash, keyType, mask,
			appInt(body, "ds_opt"), appInt(body, "rep_detect"),
			appInt(body, "daily_limit"), defaultStr(strOf(body, "prefer"), "chat"))
		if err != nil {
			apiErr(w, "创建失败", 500)
			return
		}
		s.App.CacheClear("keys")
		apiOK(w, map[string]any{"key": plain, "key_tiers": mask, "key_type": keyType})

	case "key_toggle", "key_ds_toggle", "key_rep_toggle", "key_prefer_toggle":
		body, _ := decodeJSONBody(r)
		keyID := appInt(body, "id")
		if keyID <= 0 {
			apiErr(w, "参数错误", 400)
			return
		}
		var col string
		var val any
		switch route {
		case "key_toggle":
			col, val = "enabled", boolToIntVal(body["enabled"])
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
		// 必须检查影响行数：对不存在的 id 返回 200 会让前端以为操作成功，
		// 实际什么都没改（静默失败）。key_delete / key_type_update 早已这样校验。
		affected, _, err := s.App.DB.Exec("UPDATE client_keys SET "+col+" = ? WHERE id = ?", val, keyID)
		if err != nil {
			apiErr(w, "更新失败", 500)
			return
		}
		if affected == 0 {
			apiErr(w, "密钥不存在", 400)
			return
		}
		s.App.CacheClear("keys")
		apiOK(w, map[string]any{})

	case "key_delete":
		body, _ := decodeJSONBody(r)
		keyID := appInt(body, "id")
		affected, _, err := s.App.DB.Exec("DELETE FROM client_keys WHERE id = ?", keyID)
		if err != nil || affected == 0 {
			apiErr(w, "密钥不存在", 400)
			return
		}
		s.App.CacheClear("keys")
		apiOK(w, map[string]any{})

	case "key_type_update":
		body, _ := decodeJSONBody(r)
		keyID := appInt(body, "id")
		row, err := s.App.DB.QueryRow("SELECT id, key_type, key_tiers, tier_locked FROM client_keys WHERE id = ?", keyID)
		if err != nil || row == nil {
			apiErr(w, "密钥不存在", 400)
			return
		}
		// key_tiers 缺省保持原值（同 userapi 的 key_tiers_update）：
		// 本路由也承担「只翻转 tier_locked」的请求，缺省取 0 会清空档位
		newMask := appInt(row, "key_tiers")
		if v, ok := body["key_tiers"]; ok && v != nil {
			newMask = appInt(body, "key_tiers")
		}
		// 掩码合法性：只有 bit0-3 是模型档位（初级/中级/高级/最高）。
		//
		// 与用户端 userKeysKeyTiersUpdate 保持一致：档位不再按等级拦截
		// （超出等级的档位由跨档倍率加价，见 app/crosstier.go），
		// 但**非法位必须拒绝**——脏掩码会让 KeyMaskAllowsTier 出现
		// 「谁都匹配不上」的源，表现为「密钥看着正常却什么都调不了」。
		if newMask&^15 != 0 {
			apiErr(w, "档位取值非法（只能是初级/中级/高级/最高）", 400)
			return
		}
		keyType := app.KeyTypeFromMask(newMask)
		// 前端可能直接传 key_type（如反代 6），要尊重；但只接受合法枚举值，
		// 不接受任意整数（防脏值入库后权限判定出现意外分支）。
		if v, ok := body["key_type"]; ok && v != nil {
			kt := appInt(body, "key_type")
			if kt < 0 || kt > app.KEYTypeRelay {
				apiErr(w, "密钥类型取值非法", 400)
				return
			}
			keyType = kt
		} else if nullableIntValue(row, "key_type") != nil && *nullableIntValue(row, "key_type") == app.KEYTypeRelay {
			// 原为反代密钥时必须保持 6，否则会被降级
			keyType = app.KEYTypeRelay
		}
		// 档位锁定开关：不传保持原值（见 internal/app/tiers.go 的 keyTierLocked）
		tierLocked := appInt(row, "tier_locked")
		if v, ok := body["tier_locked"]; ok && v != nil {
			tierLocked = appInt(body, "tier_locked")
			if tierLocked != 0 {
				tierLocked = 1
			}
		}
		s.App.DB.Exec("UPDATE client_keys SET key_tiers = ?, key_type = ?, tier_locked = ? WHERE id = ?",
			newMask, keyType, tierLocked, keyID)
		s.App.CacheClear("keys")
		apiOK(w, map[string]any{"key_tiers": newMask, "key_type": keyType, "tier_locked": tierLocked})

	case "key_batch":
		body, _ := decodeJSONBody(r)
		action := strOf(body, "action")
		ids := toIntList(body["ids"])
		if len(ids) == 0 {
			apiErr(w, "请选择密钥", 400)
			return
		}
		// 数组全参数化 IN 占位符，杜绝注入
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
		args := make([]any, 0, len(ids))
		for _, id := range ids {
			args = append(args, id)
		}
		var affected int64
		var err error
		switch action {
		case "delete":
			affected, _, err = s.App.DB.Exec("DELETE FROM client_keys WHERE id IN ("+placeholders+")", args...)
		case "disable":
			affected, _, err = s.App.DB.Exec("UPDATE client_keys SET enabled = 0 WHERE id IN ("+placeholders+")", args...)
		case "enable":
			affected, _, err = s.App.DB.Exec("UPDATE client_keys SET enabled = 1 WHERE id IN ("+placeholders+")", args...)
		default:
			apiErr(w, "action 必须是 delete/disable/enable", 400)
			return
		}
		if err != nil {
			apiErr(w, "批量操作失败", 500)
			return
		}
		s.App.CacheClear("keys")
		apiOK(w, map[string]any{"affected": affected})
	}
}

// ---------------------------------------------------------------- 日志
