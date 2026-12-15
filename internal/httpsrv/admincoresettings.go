// 管理端系统设置路由：注册/会话/营销/命名/路由/自用模式/调试开关。
// 豁免：235 行（200 目标线之上，240 死线之下）。原因：9 个 handler 全是 settings 表同一组键的读/写对（register / session / marketing / naming / routing 各一对），共用 SettingGet/SettingPut 与同一张表；拆开后每个文件仍是「一堆三行 get/set」，审查要来回跳。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// 从 admincore.go 拆出（原文件超 200 行硬上限）。
// 注意：与 adminsettings.go（质量/负载/CDN 扩展设置）不是同一个文件，别混。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
)

func (s *Server) adminSettings(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "register_status":
		s.adminSettingsRegisterStatus(w, r)
	case "register_set":
		s.adminSettingsRegisterSet(w, r)
	case "session_settings":
		s.adminSettingsSessionSettings(w, r)
	case "session_set":
		s.adminSettingsSessionSet(w, r)
	case "marketing_settings":
		s.adminSettingsMarketingSettings(w, r)
	case "marketing_set":
		s.adminSettingsMarketingSet(w, r)
	case "naming_settings":
		s.adminSettingsNamingSettings(w, r)
	case "naming_set":
		s.adminSettingsNamingSet(w, r)
	case "routing_settings":
		s.adminSettingsRoutingSettings(w, r)
	case "self_use_set":
		s.adminSettingsSelfUseSet(w, r)
	case "routing_set":
		s.adminSettingsRoutingSet(w, r)
	case "debug_status":
		s.adminSettingsDebugStatus(w, r)
	case "debug_set":
		s.adminSettingsDebugSet(w, r)
	}
}

// adminSettingsRegisterStatus register_status 路由分支（从 adminSettings 拆出）
func (s *Server) adminSettingsRegisterStatus(w http.ResponseWriter, r *http.Request) {
	// 对齐 PHP：附带最近 20 条注册记录（前端据此展示注册来源 IP）
	recent := []map[string]any{}
	if rows, err := s.App.DB.Query(
		`SELECT username, ip, created_at FROM user_registrations ORDER BY id DESC LIMIT 20`); err == nil {
		for _, x := range rows {
			recent = append(recent, map[string]any{
				"username":   strOf(x, "username"),
				"ip":         strOf(x, "ip"),
				"created_at": strOf(x, "created_at"),
			})
		}
	}
	apiOK(w, map[string]any{
		"enabled": app.BoolInt(s.App.SettingGet("register_enabled", "0") == "1"),
		"recent":  recent,
	})
}

// adminSettingsRegisterSet register_set 路由分支（从 adminSettings 拆出）
func (s *Server) adminSettingsRegisterSet(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	v := app.BoolToIntVal(body["enabled"])
	if err := s.App.SettingPut("register_enabled", app.Itoa(v)); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	apiOK(w, map[string]any{"enabled": v == 1})
}

// adminSettingsSessionSettings session_settings 路由分支（从 adminSettings 拆出）
func (s *Server) adminSettingsSessionSettings(w http.ResponseWriter, r *http.Request) {
	// 回给前端的是**当前生效值**（含 0/历史脏值回退到默认 120），
	// 否则设置页会显示 0（“不过期”），实际却是 120 分钟，两边口径不一致。
	apiOK(w, map[string]any{
		"idle_timeout": s.sessionIdleTimeoutMin(),
	})
}

// adminSettingsSessionSet session_set 路由分支（从 adminSettings 拆出）
func (s *Server) adminSettingsSessionSet(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	mins := appInt(body, "idle_timeout")
	// 2026-12-07 审查修复：0 不再表示“永久”。会话永不过期等于把“账号被盗后
	// 改密也赶不走”的窗口拉到无限长，因此下限从 0 提到 1 分钟，上限仍是 7 天。
	if mins < 1 || mins > 10080 {
		apiErr(w, "超时必须在 1 ~ 10080 分钟之间（不允许永不超时）", 400)
		return
	}
	s.App.SettingPut("session_idle_timeout", app.Itoa(mins))
	apiOK(w, map[string]any{"idle_timeout": mins})
}

// adminSettingsMarketingSettings marketing_settings 路由分支（从 adminSettings 拆出）
func (s *Server) adminSettingsMarketingSettings(w http.ResponseWriter, r *http.Request) {
	apiOK(w, map[string]any{
		"signup_bonus":    s.App.SettingGet("signup_bonus", "0"),
		"checkin_enabled": s.App.SettingGet("checkin_enabled", "0"),
		"checkin_min":     s.App.SettingGet("checkin_min", "0"),
		"checkin_max":     s.App.SettingGet("checkin_max", "0"),
		// 赠送额度默认有效期（天，0 = 永久）。
		// 只对「新入账且未单独指定有效期」的赠送生效，不改写已有批次。
		"grant_expire_days": s.App.SettingInt(app.SettingGrantExpireDays, 0),
		// 充值加送比例（百分比，默认 1.5，0 = 不送）。
		// 与商品无关：所有充值到账都按它加送，包括自定义金额充值。
		"topup_bonus_percent": s.App.TopupBonusPercent(),
	})
}

// adminSettingsMarketingSet marketing_set 路由分支（从 adminSettings 拆出）
func (s *Server) adminSettingsMarketingSet(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	// 金额三项先全量校验、再统一落库：0 ~ 10000 元，且 checkin_min <= checkin_max。
	// 这两个键是签到随机区间（app/redeem.go 的 CheckinRange 直接拿它们当区间），
	// 没有上限就等于「每个用户每天白送任意金额」，负数还会让区间翻成负数入账。
	//
	// 只保留浮点写入：早期第一轮循环用 app.Itoa(intOfAny(...)) 写整数，
	// 会把 0.5 截断成 0 再覆盖一次，校验通过也写不对。
	money := map[string]float64{}
	for _, k := range []string{"signup_bonus", "checkin_min", "checkin_max"} {
		v, ok := body[k]
		if !ok || v == nil {
			continue
		}
		f := moneyOf(v)
		if f < 0 || f > 10000 {
			apiErr(w, "金额必须在 0 ~ 10000 元之间", 400)
			return
		}
		money[k] = f
	}
	// min/max 只要有一边在本次提交里，就与另一边（本次值或库里现值）比一次：
	// 只提交一边时若比库里的另一边大，区间会被 CheckinRange 静默交换。
	effMin, hasMin := money["checkin_min"]
	if !hasMin {
		effMin = moneyOf(s.App.SettingGet("checkin_min", "0"))
	}
	effMax, hasMax := money["checkin_max"]
	if !hasMax {
		effMax = moneyOf(s.App.SettingGet("checkin_max", "0"))
	}
	if (hasMin || hasMax) && effMin > effMax {
		apiErr(w, "签到最小金额不能大于最大金额", 400)
		return
	}
	if v, ok := body["checkin_enabled"]; ok {
		s.App.SettingPut("checkin_enabled", app.Itoa(intOfAny(map[string]any{"v": v}, "v")))
	}
	for _, k := range []string{"signup_bonus", "checkin_min", "checkin_max"} {
		if f, ok := money[k]; ok {
			s.App.SettingPut(k, app.FmtMoney(f, 6))
		}
	}
	// 赠送默认有效期：整数天数，夹紧到 0~3650（0 = 永久，10 年已足够表达「长期」）。
	// 上限存在是为了挡住误输入（如手滑打成 99999 天）。
	if v, ok := body["grant_expire_days"]; ok {
		n := intOfAny(map[string]any{"v": v}, "v")
		if n < 0 {
			n = 0
		}
		if n > 3650 {
			n = 3650
		}
		s.App.SettingPut(app.SettingGrantExpireDays, app.Itoa(n))
	}
	// 充值加送比例：0 ~ 100（100 = 充一百送一百）。
	// 超上限直接报错而不是静默夹紧——这是动钱的方向，管理员以为存了 500%
	// 而实际只生效 100%，会对着「说好的多送」扯皮。
	if v, ok := body["topup_bonus_percent"]; ok {
		f := moneyOf(v)
		if f < 0 || f > app.MaxTopupBonusPercent {
			apiErr(w, "充值加送比例必须在 0 ~ 100 之间", 400)
			return
		}
		s.App.SettingPut(app.SettingTopupBonusPercent, app.FmtMoney(f, 4))
	}
	apiOK(w, map[string]any{})
}

// adminSettingsNamingSettings naming_settings 路由分支（从 adminSettings 拆出）
func (s *Server) adminSettingsNamingSettings(w http.ResponseWriter, r *http.Request) {
	// 契约必须与 PHP api/admin-routes/settings.php 的 naming_settings 完全一致：
	// 前端 admin-settings.js 读 n.mode / n.modes / n.examples 渲染单选按钮和示例，
	// 早期这里返回 naming_mode/expose_bare_model_ids，单选组因此渲染成空。
	apiOK(w, map[string]any{
		"mode":     s.App.NamingMode(),
		"modes":    namingModeMeta(),
		"examples": s.namingExamples(),
	})
}

// adminSettingsNamingSet naming_set 路由分支（从 adminSettings 拆出）
func (s *Server) adminSettingsNamingSet(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	if v := strOf(body, "naming_mode"); v != "" {
		valid := false
		for _, m := range app.NamingModes {
			if m == v {
				valid = true
				break
			}
		}
		if !valid {
			apiErr(w, "命名模式取值非法", 400)
			return
		}
		s.App.SettingPut("naming_mode", v)
	}
	if v, ok := body["expose_bare_model_ids"]; ok {
		s.App.SettingPut("expose_bare_model_ids", app.Itoa(app.BoolToIntVal(v)))
	}
	apiOK(w, map[string]any{})
}

// adminSettingsRoutingSettings routing_settings 路由分支（从 adminSettings 拆出）
func (s *Server) adminSettingsRoutingSettings(w http.ResponseWriter, r *http.Request) {
	paidLimit, fromSetting := s.App.PaidTokensLimit()
	// 契约对齐 PHP：前端 admin-settings-routing.js 读 use_abilities / expose_bare，
	// 早期返回 route_use_abilities/failover_max_sources，路由开关页因此完全失效。
	// 取值键必须是运行时读的键：expose_bare ← expose_bare_model_ids（键名对照见 routing_set）。
	apiOK(w, map[string]any{
		"use_abilities": s.App.SettingInt("route_use_abilities", 0),
		"expose_bare":   s.App.SettingInt("expose_bare_model_ids", 1),
		// 第14条：会话粘性 / 密钥独占的**全局默认值**。
		// 源级可在渠道弹窗里覆盖（三态 -1/0/1），这里是「没覆盖时用哪个」。
		"session_affinity": s.App.SettingInt(app.SettingSessionAffinity, 0),
		"key_exclusive":    s.App.SettingInt(app.SettingKeyExclusive, 0),
		// Trae 低思考加速：缺省开；旧库没有该键时也保持新行为。
		"trae_prefer_light_effort": s.App.SettingInt(app.SettingTraePreferLightEffort, 1),
		// 上下文付费闸门（2026-12-11）：免费固定 256K，付费档可调 500K~1M。
		// 免费档刻意不给可调——它的目的就是防白嫖，可调等于没设。
		"ctx_gate_paid_tokens":   paidLimit,
		"ctx_gate_paid_from_set": fromSetting,
		"ctx_gate_free_tokens":   app.CtxGateFreeTokens,
		"ctx_gate_paid_max":      app.CtxGatePaidMaxTokens,
		// dsh 无会话头时是否拒绝（2026-12-10）：缺省开。
		// 关掉 = 全局放开，但密钥显式选「拒绝」的仍然拦（用户明确表态优先）。
		"dsh_session_enforce": s.App.SettingInt(app.SettingDSHSessionEnforce, 1),
		// 三档冷却时长的**全局默认值**（秒）。源级可在渠道弹窗单独覆盖：
		// 源级配 0 = 跟随这里，>0 = 该源用自己的值。
		"key_cooldown_sec":    s.App.KeyCooldownSec(nil),
		"quota_cooldown_sec":  s.App.QuotaCooldownSec(nil),
		"credit_cooldown_sec": s.App.CreditCooldownSec(nil),
		// 额度冷却是否改为「锁到刷新整点」（默认 0 = 用固定时长）
		"quota_cooldown_follow_reset": s.App.SettingInt("quota_cooldown_follow_reset", 0),
		// 自用模式：开启后注册/余额/等级/卡密等运营功能整体下线
		"self_use_mode": s.App.SettingInt(app.SettingSelfUseMode, 0),
		// 故障转移上限 + 冷却总开关（2026-11-27 补露：后端早已支持，
		// routing_set 也能写，但界面上一直没有对应控件，只能改库）。
		"failover_max_sources":   s.App.FailoverMaxSources(),
		"route_cooldown_enabled": s.App.SettingInt("route_cooldown_enabled", 1),
		// 编程参考分阈值（coding_ref_threshold，默认 50）：
		// 决定模型列表里哪些模型被自动打上「编程」标记，之前也只在库里可改。
		"coding_ref_threshold": s.App.CodingRefThreshold(),
	})
}
