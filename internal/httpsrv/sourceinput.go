// 保存源请求体解析：管理端与用户端共用 parseSourceInput。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// defaultSourcePriority 源默认优先级（越小越先用；四处一致=100）。
const defaultSourcePriority = 100

// 源优先级合法区间：调度按 priority 升序，两端共用钳制防用户插队。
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
		weight := 0
		weightSet := false
		var maxConc, rpmLimit, tpmLimit *int
		var expiresAt *string
		if opts.Admin {
			if v, ok := km["shared"]; ok {
				shared = app.BoolToIntVal(v)
				sharedSet = true
			}
			// 阶段 3 账号层限额：缺省/空串保持 nil/false（不覆盖库中原值）。
			if v, ok := km["weight"]; ok && v != nil {
				weight = intOfAny(km, "weight")
				weightSet = true
			}
			maxConc = optionalLimitPtr(km, "max_concurrency")
			rpmLimit = optionalLimitPtr(km, "rpm_limit")
			tpmLimit = optionalLimitPtr(km, "tpm_limit")
			if v, ok := km["expires_at"]; ok && v != nil {
				if s := strings.TrimSpace(strOf(km, "expires_at")); s != "" {
					expiresAt = &s
				}
			}
		}
		keys = append(keys, app.SourceKeyInput{
			ID:             appInt(km, "id"),
			Note:           strOf(km, "note"),
			Value:          strOf(km, "key_value"),
			Enabled:        app.BoolToIntVal(km["enabled"]),
			Shared:         shared,
			SharedSet:      sharedSet,
			Weight:         weight,
			WeightSet:      weightSet,
			MaxConcurrency: maxConc,
			RPMLimit:       rpmLimit,
			TPMLimit:       tpmLimit,
			ExpiresAt:      expiresAt,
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
		AlipayJSON:   strOf(body, "alipay_json"),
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
	// 阶段 3 渠道扩展列：键存在才置 XxxSet=true，缺省不覆盖库中原值。
	if v, ok := body["provider_id"]; ok && v != nil {
		in.ProviderID = intOfAny(body, "provider_id")
		in.ProviderIDSet = true
	}
	if v, ok := body["weight"]; ok && v != nil {
		in.Weight = intOfAny(body, "weight")
		in.WeightSet = true
	}
	if v, ok := body["connect_timeout_ms"]; ok && v != nil {
		in.ConnectTimeoutMs = intOfAny(body, "connect_timeout_ms")
		in.ConnectTimeoutMsSet = true
	}
	if v, ok := body["max_conns"]; ok && v != nil {
		in.MaxConns = intOfAny(body, "max_conns")
		in.MaxConnsSet = true
	}
	if v, ok := body["status_reason"]; ok {
		in.StatusReason = strOf(map[string]any{"v": v}, "v")
		in.StatusReasonSet = true
	}
	if v, ok := body["disabled_at"]; ok {
		in.DisabledAt = strings.TrimSpace(strOf(map[string]any{"v": v}, "v"))
		in.DisabledAtSet = true
	}
	if v, ok := body["model_map_capability"]; ok {
		in.ModelMapCapability = jsonTextOf(v)
		in.ModelMapCapabilitySet = true
	}
	return in
}

// optionalLimitPtr 读取可选限额字段：缺失/null/空串 → nil（不限）；显式 0 保留给 app 校验。
func optionalLimitPtr(m map[string]any, key string) *int {
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	if s, isStr := v.(string); isStr && strings.TrimSpace(s) == "" {
		return nil
	}
	n := intOfAny(m, key)
	return &n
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
