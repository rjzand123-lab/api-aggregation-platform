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
	// 三条「开关」路由共用 userKeysKeyToggle，列名按 route 在白名单 switch 里选。
	// 2026-12-09 审查修复：它们此前**只登记了路由、没接分发**——switch 没有
	// 对应 case 也没有 default，于是点一下开关返回 200 空 body、库里没变，
	// 用户只会以为「点了没反应」。
	case "key_toggle", "key_ds_toggle", "key_rep_toggle", "key_prefer_toggle":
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
	// 阶段 7 T7.4：密钥访问控制（IP 白/黑名单、模型/源权限、并发/TPM）
	case "key_access_get":
		s.userKeysKeyAccessGet(w, r, user)
	case "key_access_update":
		s.userKeysKeyAccessUpdate(w, r, user)
	default:
		// 兜底：新增路由忘了接分支时必须报错，不能静默回 200 空 body。
		// 「登记了却无人处理」是最难查的一类故障——前端拿到成功、库里没变。
		apiErr(w, "未知密钥操作", 400)
	}
}

// userKeysKeys keys 路由分支（从 userKeys 拆出）
func (s *Server) userKeysKeys(w http.ResponseWriter, r *http.Request, sess *session, user map[string]any) {
	uid := appInt(user, "id")
	level := appInt(user, "level")

	rows, err := s.App.DB.Query(
		`SELECT id, name, LEFT(key_value, 12) prefix, key_type, key_tiers, tier_locked, enabled, ds_opt, rep_detect,
		        daily_limit, quota_limit, quota_used, request_count, prefer, compat_json, created_at,
		        rpm_limit, trim_accept, grant_exhaust_action, billing_mode, auto_order, dsh_session_accept,
		        auto_gen_session_id,
		        ip_whitelist, ip_blacklist, allowed_models, allowed_sources, max_concurrent, tpm_limit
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
			"key_type":    app.IntPtrOf(row, "key_type"),
			"key_tiers":   appInt(row, "key_tiers"),
			// 档位锁定：1=该密钥严格按 key_tiers（用户主动限制），
			// 0=跟随用户等级+额外额度（默认）。前端据此渲染开关。
			"tier_locked": appInt(row, "tier_locked"),
			// 额度包用尽后：0=用完即停（默认），1=继续扣余额。前端据此渲染开关。
			"grant_exhaust_action": appInt(row, "grant_exhaust_action"),
			// 计费方式：0=自动 1=按量付费 2=只用额度包（见 app/billmode.go）
			"billing_mode": appInt(row, "billing_mode"),
			// 自动模式的三段顺序（paid/balance/daily）
			"auto_order":  strOf(row, "auto_order"),
			"enabled":     appInt(row, "enabled"),
			"ds_opt":      appInt(row, "ds_opt"),
			"rep_detect":  appInt(row, "rep_detect"),
			"daily_limit": appInt(row, "daily_limit"),
			// 每分钟上限：0=按等级默认，-1=不限，>0=专属值
			"rpm_limit": appInt(row, "rpm_limit"),
			// 超长处置：-1=跟随全局，0=拒绝裁剪，1=接受裁剪
			"trim_accept": appInt(row, "trim_accept"),
			// dsh 无会话头时是否接受随机分配：-1=跟随全局，0=拒绝，1=接受
			"dsh_session_accept": appInt(row, "dsh_session_accept"),
			// 客户端未传会话 ID 时是否由平台生成：0=否（默认），1=是
			"auto_gen_session_id": appInt(row, "auto_gen_session_id"),
			"quota_limit":         floatOfAny(row["quota_limit"]),
			"quota_used":          floatOfAny(row["quota_used"]),
			"request_count":       appInt(row, "request_count"),
			"prefer":              strOf(row, "prefer"),
			// 字段兼容策略：前端据此显示「仅转换 / 转换+保底 / 原样透传」，
			// 未配置时回落到 convert_only（= 仅转换，转不了原样发送）
			"compat":     compatOfRow(row),
			"created_at": strOf(row, "created_at"),
		})
		// 阶段 7 T7.4：访问控制字段（IP 白/黑名单、模型/源权限、并发/TPM）
		mergeKeyAccessFields(list[len(list)-1], row)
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
	// API 权限暂停期间不能新建密钥（2026-12-09）：已经不能调用 /v1，
	// 再让用户建新密钥只会让他以为「换把钥匙就能绕过去」。
	if s.App.APIBanOf(uid) != nil {
		apiErr(w, "API 权限已暂停：请求含平台禁止的内容。请在「工单」提交申诉，管理员核实后恢复。", 403)
		return
	}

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
	// 名称长度：client_keys.name 是 varchar(100)，按字符收窄到 60。
	// 不校验时超长值由 MySQL 截断或直接报错，用户看到的是「创建失败」，
	// 而库里可能已经写进一条名字被截断的密钥。
	if len([]rune(name)) > maxKeyNameLen {
		apiErr(w, "密钥名称不能超过 60 个字符", 400)
		return
	}
	// 数量上限（2026-12-09 审查）：此前完全没有任何按用户的条数限制，
	// 建密钥不花钱，可以无限建——每把密钥都带自己的 rpm / 日限额维度，
	// 等于把限流拆成任意多份。
	if kr, err := s.App.DB.QueryRow(
		"SELECT COUNT(*) c FROM client_keys WHERE user_id = ?", uid); err == nil &&
		intOfAny(kr, "c") >= maxKeysPerUser {
		apiErr(w, "密钥数量已达上限（50 条），请先删除不再使用的密钥", 400)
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
	// 常用偏好允许在创建时一次设好（2026-12-10），不必建完再逐个进设置。
	// 校验口径与建后修改完全一致，解析细节见 userapi_keyprefs_parse.go。
	prefs, prefErr := parseCreateKeyPrefs(body)
	if prefErr != "" {
		apiErr(w, prefErr, 400)
		return
	}
	// 阶段 7 T7.4：访问控制 6 列（未提交 = 空/0 = 不限，存量与老表单行为不变）
	limits, limErr := parseKeyAccessLimits(body)
	if limErr != true {
		apiErr(w, "并发上限与 TPM 上限必须是非负整数", 400)
		return
	}
	accessArgs := keyAccessInsertArgs(limits)
	args := append([]any{uid, name, keyHash, keyType, mask,
		appInt(body, "ds_opt"), appInt(body, "rep_detect"), clampKeyDailyLimit(appInt(body, "daily_limit")),
		app.OrDefault(strOf(body, "prefer"), "chat"),
		keyRPMLimit(body), prefs.trim, prefs.quota, prefs.compatJSON, prefs.dsh, prefs.autoGen},
		accessArgs...)
	_, _, err = s.App.DB.Exec(
		`INSERT INTO client_keys (user_id, name, key_value, key_type, key_tiers, enabled, ds_opt, rep_detect, daily_limit, prefer, rpm_limit, trim_accept, quota_limit, compat_json, dsh_session_accept, auto_gen_session_id, `+
			keyAccessColumns+`)
		 VALUES (?,?,?,?,?,1,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, args...)
	if err != nil {
		apiErr(w, "创建失败", 500)
		return
	}
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{"key": plain, "key_tiers": mask, "key_type": keyType})
}

// resolveKeyCreatePerms 已拆到 userapi_keyperms.go（纯权限计算，与路由处理器分离）。
