// 保存源的请求体解析：管理端与用户端共用一套（2026-12-07 审查 #4）。
//
// ## 为什么必须共用
//
// 同一个 app.SaveSourceInput 原本由 admin-sources-save.go 与 userapi_part6.go
// 各手写一份：keys[] 子循环 13 行逐字相同，13 个字段的映射除一处外全部同串。
// 而那一处已经分叉 —— Priority 缺省时管理端落 100、用户端落 0，而
// api_sources.priority 的语义是「越小越先被使用」，于是用户自建的源排到了
// 全部全局渠道之前（调度器先试它，再由它决定是否 failover）。
//
// 现在只有 parseSourceInput 一份：字段映射、默认值、钳负都在这里，
// 两端各留自己的鉴权分支与 admin 专有的 tier/thinking_mode 落库段。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

// defaultSourcePriority 源优先级的默认值（数字越小越先被使用）
//
// 这个数在四处出现，必须同一个：api_sources.priority 列默认值 100
// （install/schema_gen.go）、管理端弹窗、用户端弹窗（static/js 的
// value 默认 100）、以及下面 parseSourceInput 里这一处。
//
// 用户端曾缺省落 0（比所有渠道都小），保存一次源就把自己的源顶到最前，
// 直接改变全站的路由顺序 —— 这是 2026-12-07 审查 #4 指出的分叉。
const defaultSourcePriority = 100

// 源优先级的合法区间（数字越小越先被使用）
//
// 调度按 priority 升序（internal/app/selector_part2.go:66），而用户自建的源
// 也进同一张表：不钳的话，用户填 -99999 就能把自己的源排到全部全局源之前，
// 由他来「决定」全站先试哪条上游（包括他自己的、可控的地址）。
// 上限只是防离谱大数（int 溢出到负数、或让该源永远排最后）。
//
// 两端共用本函数：管理端要排到 1 以下属于配置错误，同样钳住更安全。
const (
	minSourcePriority = 1
	maxSourcePriority = 10000
)

// clampSourcePriority 把优先级夹到 [minSourcePriority, maxSourcePriority]
//
// 0 及负数一律归 1：0 在列默认值里是「没填」，但走到这里说明调用方显式给了值，
// 显式给 0 的意图只可能是「排最前」——给 1 是这个意图的最小合法值。
func clampSourcePriority(v int) int {
	if v < minSourcePriority {
		return minSourcePriority
	}
	if v > maxSourcePriority {
		return maxSourcePriority
	}
	return v
}

// sourceInputOpts 两端解析的差异开关（其余字段两端完全一致）
type sourceInputOpts struct {
	// Admin 管理端表单带「会话粘性 / 密钥独占 / 三档冷却」控件，按三态解析；
	// 用户端没有这些控件，必须让写库层保持库中原值（见 PreserveFeatureFlags），
	// 否则保存一次就把「跟随全局」改成「强制关闭」。
	Admin bool
}

// parseSourceInput 保存源的请求体 → app.SaveSourceInput
//
// 只做解析与归一，不碰库、不鉴权：归属校验（用户端 user_id 来自会话、
// 管理端来自 body）与反代渠道权限都在调用方各自的分支里。
func parseSourceInput(body map[string]any, userID int, opts sourceInputOpts) app.SaveSourceInput {
	keysIn, _ := body["keys"].([]any)
	keys := make([]app.SourceKeyInput, 0, len(keysIn))
	for _, k := range keysIn {
		km, ok := k.(map[string]any)
		if !ok {
			continue
		}
		// shared 只在管理端表单里出现（账号是管理员采购侧的配置）。
		// SharedSet 用来区分「提交了 0」与「没提交」——见 app.SourceKeyInput。
		shared := 0
		sharedSet := false
		if opts.Admin {
			if v, ok := km["shared"]; ok {
				shared = app.BoolToIntVal(v)
				sharedSet = true
			}
		}
		keys = append(keys, app.SourceKeyInput{
			ID:        appInt(km, "id"),
			Note:      strOf(km, "note"),
			Value:     strOf(km, "key_value"),
			Enabled:   app.BoolToIntVal(km["enabled"]),
			Shared:    shared,
			SharedSet: sharedSet,
		})
	}
	in := app.SaveSourceInput{
		ID:           appInt(body, "id"),
		UserID:       userID,
		Name:         strOf(body, "name"),
		BaseURL:      strOf(body, "base_url"),
		Protocol:     strOf(body, "protocol"),
		BalanceURL:   strOf(body, "balance_url"),
		Priority:     clampSourcePriority(defaultInt(appInt(body, "priority"), defaultSourcePriority)),
		Status:       app.BoolToIntVal(body["status"]),
		UseProxy:     app.BoolToIntVal(body["use_proxy"]),
		Models:       toStringList(body["models"]),
		VisionModels: toStringList(body["vision_models"]),
		ModelMap:     toStringMap(body["model_map"]),
		ModelAliases: toStringMap(body["model_aliases"]),
		ExtraHeaders: toStringMap(body["extra_headers"]),
		RateLimit:    strOf(body, "rate_limit_codes"),
		Keys:         keys,
	}
	if !opts.Admin {
		// 用户端表单没有这些控件：保持库中原值，不让结构体零值覆盖
		in.PreserveFeatureFlags = true
		return in
	}
	// 管理端三态开关：缺省必须回 -1（跟随全局）而不是 0（强制关闭）。
	// 普通源表单没有这两个控件，按 0 写入会让它的行为与全局开关对不上。
	in.SessionAffinity = triState(body, "session_affinity")
	in.KeyExclusive = triState(body, "key_exclusive")
	// 三档冷却时长（秒）：0 = 跟随全局默认，>0 = 该源单独指定。
	// 表单没填时 appInt 返回 0，正好落到「跟随全局」，不需要额外哨兵值。
	in.KeyCooldownSec = appInt(body, "key_cooldown_sec")
	in.QuotaCooldownSec = appInt(body, "quota_cooldown_sec")
	in.CreditCooldownSec = appInt(body, "credit_cooldown_sec")
	// 额度冷却是否锁到刷新整点（1=是，0=用固定时长）
	in.QuotaCooldownFollowReset = appInt(body, "quota_cooldown_follow_reset")
	return in
}

// apiSourceSaved 保存源的统一响应：回 id，附带「保存成功但不会生效」的提醒
//
// warnings 是别名与真名撞车这类问题，前端展示为提示而非错误（不阻断保存）。
// 两端各写一遍这 4 行没有意义，且两处一旦分叉用户与管理员的提示就会不同。
func apiSourceSaved(w http.ResponseWriter, res app.SaveSourceResult) {
	out := map[string]any{"id": res.ID}
	if len(res.Warnings) > 0 {
		out["warnings"] = res.Warnings
	}
	apiOK(w, out)
}
