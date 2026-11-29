// 用户端密钥管理路由（userKeys）。
//
// 从 userapi.go 拆出（原文件 1318 行，超 200 行硬上限）。
// 说明：userKeys 单函数 294 行，内部按 route 分支且各分支共享 uid/level 前置计算，
// 进一步拆分需改动局部变量作用域（有行为风险），故按「函数整体独立成文件」处理。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

func (s *Server) userKeys(w http.ResponseWriter, r *http.Request, route string, sess *session, user map[string]any) {
	switch route {
	case "keys":
		s.userKeysKeys(w, r, sess, user)
	case "key_create":
		s.userKeysKeyCreate(w, r, sess, user)
	case "key_toggle":
		s.userKeysKeyToggle(w, r, route, sess, user)
	case "key_compat_set":
		s.userKeysKeyCompatSet(w, r, sess, user)
	case "key_delete":
		s.userKeysKeyDelete(w, r, sess, user)
	case "key_tiers_update":
		s.userKeysKeyTiersUpdate(w, r, sess, user)
	case "key_quota":
		s.userKeysKeyQuota(w, r, sess, user)
	case "key_limit_update":
		s.userKeysKeyLimitUpdate(w, r, user)
	}
}

// userKeysKeys keys 路由分支（从 userKeys 拆出）
func (s *Server) userKeysKeys(w http.ResponseWriter, r *http.Request, sess *session, user map[string]any) {
	uid := appInt(user, "id")
	level := appInt(user, "level")

	rows, err := s.App.DB.Query(
		`SELECT id, name, LEFT(key_value, 12) prefix, key_type, key_tiers, tier_locked, enabled, ds_opt, rep_detect,
		        daily_limit, quota_limit, quota_used, request_count, prefer, compat_json, created_at,
		        rpm_limit, trim_accept
		 FROM client_keys WHERE user_id = ? ORDER BY id DESC`, uid)
	if err != nil {
		apiErr(w, "查询失败", 500)
		return
	}
	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, map[string]any{
			"id":          appInt(row, "id"),
			"name":        strOf(row, "name"),
			"key_preview": "已创建（明文仅创建时显示一次）",
			"key_type":    nullableInt(row, "key_type"),
			"key_tiers":   appInt(row, "key_tiers"),
			// 档位锁定：1=该密钥严格按 key_tiers（用户主动限制），
			// 0=跟随用户等级+额外额度（默认）。前端据此渲染开关。
			"tier_locked": appInt(row, "tier_locked"),
			"enabled":     appInt(row, "enabled"),
			"ds_opt":      appInt(row, "ds_opt"),
			"rep_detect":  appInt(row, "rep_detect"),
			"daily_limit": appInt(row, "daily_limit"),
			// 每分钟上限：0=按等级默认，-1=不限，>0=专属值
			"rpm_limit": appInt(row, "rpm_limit"),
			// 超长处置：-1=跟随全局，0=拒绝裁剪，1=接受裁剪
			"trim_accept":   appInt(row, "trim_accept"),
			"quota_limit":   floatOfAny(row["quota_limit"]),
			"quota_used":    floatOfAny(row["quota_used"]),
			"request_count": appInt(row, "request_count"),
			"prefer":        strOf(row, "prefer"),
			// 字段兼容策略：前端据此显示「仅转换 / 转换+保底 / 原样透传」，
			// 未配置时回落到 convert_only（= 仅转换，转不了原样发送）
			"compat":     compatOfRow(row),
			"created_at": strOf(row, "created_at"),
		})
	}
	// is_contributor：该用户是否贡献者 → 前端据此在密钥列表与档位弹窗
	// 显示「专享」（专享由身份派生，不存 key_tiers）。
	apiOK(w, map[string]any{"keys": list, "level": level,
		"is_contributor": appInt(user, "is_contributor") == 1})
}

// userKeysKeyCreate key_create 路由分支（从 userKeys 拆出）
func (s *Server) userKeysKeyCreate(w http.ResponseWriter, r *http.Request, sess *session, user map[string]any) {
	uid := appInt(user, "id")
	level := appInt(user, "level")

	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	name := strings.TrimSpace(strOf(body, "name"))
	if name == "" {
		apiErr(w, "请填写密钥名称", 400)
		return
	}
	// 密钥明文：sk- + 32 位随机
	plain := "sk-" + randomHex(48)
	keyHash := app.HashKey(plain)

	mask, keyType, errMsg := s.resolveKeyCreatePerms(uid, level, body)
	if errMsg != "" {
		apiErr(w, errMsg, 403)
		return
	}
	_, _, err = s.App.DB.Exec(
		`INSERT INTO client_keys (user_id, name, key_value, key_type, key_tiers, enabled, ds_opt, rep_detect, daily_limit, prefer, rpm_limit, trim_accept)
		 VALUES (?,?,?,?,?,1,?,?,?,?,?,?)`,
		uid, name, keyHash, keyType, mask,
		appInt(body, "ds_opt"), appInt(body, "rep_detect"), appInt(body, "daily_limit"),
		defaultStr(strOf(body, "prefer"), "chat"),
		keyRPMLimit(body), keyTrimAccept(body))
	if err != nil {
		apiErr(w, "创建失败", 500)
		return
	}
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{"key": plain, "key_tiers": mask, "key_type": keyType})
}

// resolveKeyCreatePerms 计算新建密钥的档位掩码与类型（含提权防护）
//
// 档位：用户等级 + 额外额度共同决定可创建范围。
// 用 EffectiveUserTierMaskFor 而不是 UserAllowedTierMask：
// 持有有效额外额度的用户（免费→高级等）在这里才能勾到高档位。
// 额度用尽/过期后该函数自动回到纯等级掩码，已建好的密钥在运行时
// 由 EffectiveTierMask 裁剪回落，不需要回来改密钥。
//
// 反代标记：必须显式读 body.key_type。
//
// 曾经这里完全不读 key_type，只按 mask 推导类型：
//
//	keyType := app.KeyTypeFromMask(mask)
//
// 前端勾「反代渠道」发的是 {"key_type":6} 且纯反代不带 key_tiers，
// 于是 mask=0 → 被下面 `if mask == 0 { mask = allowed }` 补成该等级的最大掩码
// → KeyTypeFromMask(15) = 5（全权限），key_type=6 被彻底丢掉。
//
// 后果是**提权**：用户点「反代渠道」得到一把 key_type=5 的全权限密钥。
// 而 SourceAllowedFor 对 key_type=5 是「反代源和普通源全放行」
// （见 internal/app/sources.go 的 relay 分支），比真正的反代密钥(6)权限更大
// ——6 走普通源时还受 tierMask 限制，5 连这层限制都绕过。
//
// 返回 (掩码, 密钥类型, 错误文案)。
func (s *Server) resolveKeyCreatePerms(uid, level int, body map[string]any) (int, int, string) {
	mask := appInt(body, "key_tiers")
	allowed := s.App.EffectiveUserTierMaskFor(uid, level)

	isRelay := false
	if v, ok := body["key_type"]; ok && v != nil && appInt(body, "key_type") == app.KEYTypeRelay {
		isRelay = true
	}
	// 反代标记：**不再有等级门槛**（2026-11-27）。
	//
	// 需求：「反代渠道现在等于最高等级的……初级也可以调用，但是是走阶梯的，
	// 反正我们有倍率在那儿」。反代渠道既然等同最高档，能否使用它就应当由
	// **档位勾选 + 跨档倍率**决定，而不是再额外要求 level>=3：
	//
	//	勾了最高档（bit3）→ 可调反代渠道，按 ×2.0 计费
	//	没勾最高档        → 调不到反代渠道
	//
	// 因此这里删掉了原先的 `if isRelay && !UserRelayAllowed(uid) → 拒绝`。
	// 注意 key_type=6 仍保留为「纯反代密钥」的标记（不授权任何公共档位），
	// 它现在与「勾了最高的普通密钥」在访问反代渠道上等价。
	//
	// 安全边界不变：能不能**创建反代渠道源**（供给侧、要托管上游凭据）
	// 仍由 users.relay_enabled 逐用户开通（见 UserCanCreateRelaySource），
	// 那是完全不同的一件事，不受本次放开影响。
	if mask == 0 {
		// 纯反代密钥：掩码就该是 0（不授权任何公共档位），
		// 不能再补成 allowed，否则等于顺手送了一份档位权限。
		if !isRelay {
			mask = allowed
		}
	}
	// 档位不再按等级拦截（2026-11-27）：超出等级的档位由跨档倍率加价
	// （见 app/crosstier.go：跨 1 档 ×1.3、跨 2 档 ×1.6、跨 3 档 ×2.0），
	// 而不是拒绝创建。这里只拦非法值（掩码只有 bit0-3，超出即脏数据）。
	if mask&^15 != 0 {
		return 0, 0, "档位取值非法"
	}
	keyType := app.KeyTypeFromMask(mask)
	if isRelay {
		keyType = app.KEYTypeRelay
	}
	return mask, keyType, ""
}
