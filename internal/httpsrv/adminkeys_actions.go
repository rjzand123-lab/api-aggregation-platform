// 管理端密钥写操作：建密钥 / 各开关 / 删除 / 类型与档位更新。
//
// 从 adminkeys.go 拆出（该文件原 adminKeys 函数 211 行，超函数 50 行目标线）。
// 拆分依据：本文件全是「改库 + CacheClear("keys")」的写路径，与 adminkeys_list.go
// 的只读查询职责不同；每个 handler 一个分支，行为与拆分前逐字一致。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

// adminKeysCreate 新建密钥（key_create）
func (s *Server) adminKeysCreate(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	plain := "sk-" + randomHex(48)
	keyHash := app.HashKey(plain)
	name := app.OrDefault(strings.TrimSpace(strOf(body, "name")), "未命名密钥")
	// 档位掩码：只允许 bit0-3（初级/中级/高级/最高）。
	//
	// 档位不再按用户等级裁剪（2026-11-27）：超出等级的档位由跨档倍率
	// 加价（见 app/crosstier.go），与用户端建密钥口径一致。
	// 但非法位必须拒绝——见 key_type_update 处的同类校验。
	mask := appInt(body, "key_tiers")
	if mask == 0 {
		mask = 8 // 未指定：给最高档（管理端建密钥通常是为了能用全部）
	}
	if mask&^15 != 0 {
		apiErr(w, "档位取值非法（只能是初级/中级/高级/最高）", 400)
		return
	}
	// 先校验非法位，再收敛单档位；反过来脏位会被收敛函数悄悄丢掉。
	// 单档位收敛（2026-12-04）：多档位取最高的一档。
	if mask&^15 != 0 {
		apiErr(w, "档位取值非法（只能是初级/中级/高级/最高）", 400)
		return
	}
	mask = app.SingleTierMask(mask)
	// key_type 由掩码推导，不接受客户端指定（2026-12-12 反代类型退场后，
	// 类型与档位是一一对应的纯投影，见 app.KeyTypeFromMask）。
	keyType := app.KeyTypeFromMask(mask)
	var userID any
	if uid := appInt(body, "user_id"); uid > 0 {
		// 归属校验（2026-12-09 审计修复 #8）：改前只要 user_id>0 就写库，
		// 不查 users 表，可建出指向不存在用户的孤儿密钥——它永久 401
		// （鉴权时 UserByID 失败）却占着 key_value 唯一键，管理员还看不到原因。
		if row, qerr := s.App.DB.QueryRow("SELECT id FROM users WHERE id = ?", uid); qerr != nil || row == nil {
			apiErr(w, "用户不存在", 400)
			return
		}
		userID = uid
	}
	// 日限额范围（2026-12-09 审计修复 #8）：0 的语义是「不限」
	// （见 internal/httpsrv/chat_preflight.go:26-35：daily > 0 才计限），
	// 负数与超大值都是脏值，夹到 0..1000000。
	dailyLimit := appInt(body, "daily_limit")
	if dailyLimit < 0 {
		dailyLimit = 0
	}
	if dailyLimit > 1000000 {
		dailyLimit = 1000000
	}
	// 阶段 7 T7.4：访问控制 6 列（未提交 = 空/0 = 不限）
	limits, limOK := parseKeyAccessLimits(body)
	if !limOK {
		apiErr(w, "并发上限与 TPM 上限必须是非负整数", 400)
		return
	}
	args := append([]any{userID, name, keyHash, keyType, mask,
		appInt(body, "ds_opt"), appInt(body, "rep_detect"),
		dailyLimit, app.OrDefault(strOf(body, "prefer"), "chat"),
		keyRPMLimit(body), keyTrimAccept(body), keyAutoGenSessionID(body)},
		keyAccessInsertArgs(limits)...)
	_, _, err = s.App.DB.Exec(
		`INSERT INTO client_keys (user_id, name, key_value, key_type, key_tiers, enabled,
	        ds_opt, rep_detect, daily_limit, prefer, rpm_limit, trim_accept, auto_gen_session_id, `+
			keyAccessColumns+`)
	 VALUES (?,?,?,?,?,1,?,?,?,?,?,?,?,?,?,?,?,?,?)`, args...)
	if err != nil {
		apiErr(w, "创建失败", 500)
		return
	}
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{"key": plain, "key_tiers": mask, "key_type": keyType})
}

// adminKeysToggle 各开关分支（key_toggle / key_ds_toggle / key_rep_toggle / key_prefer_toggle）
func (s *Server) adminKeysToggle(w http.ResponseWriter, r *http.Request, route string) {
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
		col, val = "enabled", app.BoolToIntVal(body["enabled"])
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
}

// adminKeysDelete 删除密钥（key_delete）
func (s *Server) adminKeysDelete(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	keyID := appInt(body, "id")
	affected, _, err := s.App.DB.Exec("DELETE FROM client_keys WHERE id = ?", keyID)
	if err != nil || affected == 0 {
		apiErr(w, "密钥不存在", 400)
		return
	}
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{})
}

// adminKeysTypeUpdate 类型/档位/锁定更新（key_type_update）
func (s *Server) adminKeysTypeUpdate(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	keyID := appInt(body, "id")
	row, err := s.App.DB.QueryRow("SELECT id, key_type, key_tiers, tier_locked, billing_mode, auto_order FROM client_keys WHERE id = ?", keyID)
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
	// 必须先校验再收敛：SingleTierMask 会丢弃高位，先收敛会让脏位被静默吞掉。
	if newMask&^15 != 0 {
		apiErr(w, "档位取值非法（只能是初级/中级/高级/最高）", 400)
		return
	}
	// 单档位收敛（2026-12-04）：同创建路径，多档位取最高的一档。
	newMask = app.SingleTierMask(newMask)
	// key_type 由掩码推导，不接受客户端指定（同上）。
	keyType := app.KeyTypeFromMask(newMask)
	// 档位锁定开关：不传保持原值（见 internal/app/tiers.go 的 keyTierLocked）
	tierLocked := appInt(row, "tier_locked")
	if v, ok := body["tier_locked"]; ok && v != nil {
		tierLocked = appInt(body, "tier_locked")
		if tierLocked != 0 {
			tierLocked = 1
		}
	}
	// 计费方式（2026-12-08）：不传保持原值（同档位缺省处理）
	billingMode := app.BillingModeOf(row)
	if v, ok := body["billing_mode"]; ok && v != nil {
		billingMode = app.ClampBillingMode(appInt(body, "billing_mode"))
	}
	autoOrder := app.AutoOrderOf(row)
	if v, ok := body["auto_order"]; ok && v != nil {
		autoOrder = app.AutoOrderOf(map[string]any{"auto_order": v})
	}
	s.App.DB.Exec("UPDATE client_keys SET key_tiers = ?, key_type = ?, tier_locked = ?, billing_mode = ?, auto_order = ? WHERE id = ?",
		newMask, keyType, tierLocked, billingMode, app.JoinAutoOrder(autoOrder), keyID)
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{"key_tiers": newMask, "key_type": keyType, "tier_locked": tierLocked, "billing_mode": billingMode, "auto_order": app.JoinAutoOrder(autoOrder)})
}
