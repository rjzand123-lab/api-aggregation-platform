// 候选构建与排除原因聚合：渠道/账号/能力/状态/并发/限额过滤（上下文见 dispatch_strategy_common.go）。
package app

import (
	"sort"
	"strings"
)

// ---- 候选构建 ----

// buildDispatchCandidates 构建渠道×账号候选并过滤；排除项写入 ctx.Excluded。
func (a *App) buildDispatchCandidates(ctx *DispatchContext) []DispatchCandidate {
	req := &ctx.Req
	sources := ctx.Sources
	if sources == nil && a != nil {
		sources = a.SourcesForUser(ctx.userIDPtr())
	}
	skipCh := dispatchIntSet(req.ExcludeIDs)
	skipAcct := dispatchIntSet(req.ExcludeAccountIDs)
	out := make([]DispatchCandidate, 0, len(sources)*2)
	for _, src := range sources {
		chID := intOf(src, "id")
		if chID <= 0 {
			continue
		}
		if req.ForceChannelID > 0 && chID != req.ForceChannelID {
			continue
		}
		if reason, detail := ctx.channelExcludeReason(src, chID, skipCh); reason != "" {
			ctx.exclude("channel", chID, reason, detail)
			continue
		}
		if req.HasVision && !ctx.channelSupportsVision(src, chID) {
			ctx.exclude("channel", chID, "vision_unsupported", "渠道/模型不支持视觉输入")
			continue
		}
		if maxConns := intOf(src, "max_conns"); maxConns > 0 && !ctx.channelConcurrencyOK(chID, maxConns) {
			ctx.exclude("channel", chID, "concurrency_limit", "渠道并发已达 max_conns="+Itoa(maxConns))
			continue
		}
		accounts := ctx.accountsFor(chID)
		if len(accounts) == 0 {
			// 老库 api_key 渠道没有 source_keys 行：保留渠道级候选，由 failover 走 api_key 兜底。
			if ctx.Accounts != nil || ctx.App == nil {
				ctx.exclude("channel", chID, "no_capacity", "渠道下没有可用账号")
				continue
			}
			cand := ctx.buildCandidate(src, nil, chID, 0)
			cand.channelConcChecked = true
			out = append(out, cand)
			continue
		}
		kept := 0
		for _, sk := range accounts {
			acctID := intOf(sk, "id")
			if acctID <= 0 {
				continue
			}
			if skipAcct[acctID] {
				ctx.exclude("account", acctID, "excluded", "本轮已失败账号，不再重选")
				continue
			}
			if reason, detail := ctx.accountExcludeReason(src, sk, acctID); reason != "" {
				ctx.exclude("account", acctID, reason, detail)
				continue
			}
			cand := ctx.buildCandidate(src, sk, chID, acctID)
			cand.channelConcChecked = true
			out = append(out, cand)
			kept++
		}
		if kept == 0 {
			ctx.exclude("channel", chID, "no_capacity", "渠道下没有可用账号")
		}
	}
	return out
}

// channelExcludeReason 渠道级排除：停用/已失败/档位权限/模型/协议/限流/冷却/熔断。
func (ctx *DispatchContext) channelExcludeReason(src map[string]any, chID int, skip map[int]bool) (string, string) {
	req := &ctx.Req
	if skip[chID] {
		return "excluded", "本轮已失败渠道，不再重选"
	}
	if intOf(src, "status") != 1 {
		return "disabled", "渠道已停用"
	}
	if req.TierHint != nil && intOf(src, "tier") != *req.TierHint {
		return "tier_denied", "档位不满足显式档位约束"
	}
	if ctx.App != nil {
		if !ctx.App.SourceRouteAllowedRelay(req.KeyType, src, ctx.userIDPtr(), req.TierMask, req.RelayAllowed) {
			return "tier_denied", "密钥档位/权限不允许"
		}
		if !req.Auto && !ctx.App.sourceSupportsModel(src, req.PublicModel) {
			return "unsupported_model", "渠道不支持模型 " + req.PublicModel
		}
	} else if !req.Auto {
		if !SourceSupports(src, req.PublicModel) {
			return "unsupported_model", "渠道不支持模型 " + req.PublicModel
		}
	}
	if ResponseSideUnsupported(strOf(src, "protocol")) {
		return "unsupported_protocol", "响应侧协议不支持"
	}
	if ctx.sourceRateLimited(chID, req.PublicModel) {
		return "rate_limited", "渠道分钟限流"
	}
	if ctx.sourceCooldown(chID) {
		return "cooldown", "渠道冷却中"
	}
	if !ctx.circuitAllow("provider", intOf(src, "provider_id")) {
		return "circuit_open", "供应商熔断中"
	}
	if !ctx.circuitAllow("channel", chID) {
		return "circuit_open", "渠道熔断中"
	}
	return "", ""
}

// accountExcludeReason 账号级排除：启用/过期/降级/冷却/积分/熔断/并发/RPM/TPM。
func (ctx *DispatchContext) accountExcludeReason(src, sk map[string]any, acctID int) (string, string) {
	if intOf(sk, "enabled") != 1 {
		return "disabled", "账号已停用"
	}
	lim := AccountLimitsFromRow(sk)
	if lim.ExpiresAt != nil {
		if t, ok := parseExpiresAtTime(*lim.ExpiresAt); ok && !t.After(ctx.Now) {
			return "expired", "账号已过期（" + *lim.ExpiresAt + "）"
		}
	}
	if intOf(sk, "consecutive_fail") >= SourceKeyMaxFail {
		return "degraded", "连续失败 " + Itoa(intOf(sk, "consecutive_fail")) + " 次已降级"
	}
	if ctx.keyCooldown(acctID) {
		return "cooldown", "账号限流冷却中"
	}
	if ctx.quotaCooldown(src, sk) {
		return "cooldown", "账号额度耗尽冷却中"
	}
	if ctx.creditExhausted(src, sk) {
		return "cooldown", "账号积分用完"
	}
	if !ctx.circuitAllow("account", acctID) {
		return "circuit_open", "账号熔断中"
	}
	if lim.MaxConcurrency != nil && *lim.MaxConcurrency > 0 && ctx.accountConcurrency(acctID) >= *lim.MaxConcurrency {
		return "concurrency_limit", "账号并发已达 max_concurrency=" + Itoa(*lim.MaxConcurrency)
	}
	if lim.RPMLimit != nil && ctx.rpmExceeded(acctID, lim.RPMLimit) {
		return "rpm_limit", "账号 RPM 已达上限 " + Itoa(*lim.RPMLimit)
	}
	if lim.TPMLimit != nil && !ctx.tpmAllowed(acctID, lim.TPMLimit) {
		return "tpm_limit", "账号 TPM 已达上限 " + Itoa(*lim.TPMLimit)
	}
	return "", ""
}

// channelSupportsVision 渠道（×上游模型）是否支持视觉；能力未知时不做判定。
func (ctx *DispatchContext) channelSupportsVision(src map[string]any, chID int) bool {
	if ctx.Req.Auto {
		return SourceHasVision(src)
	}
	model := strings.TrimSpace(ctx.Req.PublicModel)
	capModel, upModel := model, ""
	if ctx.App != nil && model != "" {
		id := ctx.App.ResolveModelIdentityFor(src, model)
		capModel = id.CapabilityModelID
		upModel = id.UpstreamModelNameOf()
		if capModel == "" {
			capModel = model
		}
		if cap, ok := ctx.App.EffectiveCapability(chID, capModel); ok && cap != nil && cap.Vision != nil {
			return *cap.Vision
		}
	}
	if mm := ctx.metaFor(chID, capModel, upModel, model); mm != nil && mm.Vision != 0 {
		return mm.Vision > 0
	}
	raw := jsonStrings(strOf(src, "vision_models"))
	if len(raw) == 0 {
		return true // 能力未知不做判定（阶段 3 语义）
	}
	for _, v := range raw {
		if v == "*" {
			return true
		}
	}
	for _, v := range raw {
		if v == model || (capModel != "" && v == capModel) || (upModel != "" && v == upModel) {
			return true
		}
	}
	return false
}

// accountsFor 渠道下账号行：优先上下文注入，其次 SourceKeysEnabled。
func (ctx *DispatchContext) accountsFor(channelID int) []map[string]any {
	if ctx.Accounts != nil {
		if rows, ok := ctx.Accounts[channelID]; ok {
			return rows
		}
	}
	if ctx.App == nil {
		return nil
	}
	return ctx.App.SourceKeysEnabled(channelID)
}

// metaFor 按渠道+候选模型名查 model_meta（上下文注入或 App 缓存）。
func (ctx *DispatchContext) metaFor(channelID int, models ...string) *ModelMeta {
	if ctx.Meta == nil {
		return nil
	}
	row := ctx.Meta[channelID]
	if row == nil {
		return nil
	}
	for _, m := range models {
		if m == "" {
			continue
		}
		if mm := row[m]; mm != nil {
			return mm
		}
	}
	return nil
}

// buildCandidate 组装单个候选并填充权重/成本/延迟/成功率/并发。
func (ctx *DispatchContext) buildCandidate(src, sk map[string]any, chID, acctID int) DispatchCandidate {
	req := &ctx.Req
	cand := DispatchCandidate{
		ProviderID: intOf(src, "provider_id"), ChannelID: chID, AccountID: acctID,
		AccountKey: keyAccountKey(sk),
		Cost:       -1, SuccessRate: dispatchSuccessNeutral,
		Concurrency: ctx.accountConcurrency(acctID),
		Channel:     src, Account: sk,
	}
	cand.ChannelWeight = dispatchMapIntOr(src, "weight", 100)
	cand.AccountWeight = AccountLimitsFromRow(sk).Weight
	capModel := ""
	if req.PublicModel != "" {
		if ctx.App != nil {
			id := ctx.App.ResolveModelIdentityFor(src, req.PublicModel)
			cand.UpstreamModel = id.UpstreamModelNameOf()
			capModel = id.CapabilityModelID
		} else {
			cand.UpstreamModel = SourceMapModel(src, req.PublicModel)
			capModel = cand.UpstreamModel
		}
	}
	if mm := ctx.metaFor(chID, capModel, cand.UpstreamModel, req.PublicModel); mm != nil {
		if mm.SpeedMs > 0 {
			cand.LatencyMs = mm.SpeedMs
		}
		if mm.Multiplier != nil {
			cand.Cost = *mm.Multiplier
		}
	}
	if ctx.Stats != nil {
		if lat, ok := ctx.Stats.LatencyMs[chID]; ok && lat > 0 {
			cand.LatencyMs = lat
		}
		if sr, ok := ctx.Stats.SuccessRate[chID]; ok {
			cand.SuccessRate = sr
		}
	}
	if sk != nil && intOf(sk, "id") > 0 {
		cand.rateChecked = true
	}
	// 候选构建阶段已执行完整健康过滤（冷却/熔断/过期/降级），health 策略对构建产物不重复调用
	// CircuitAllow（其半开探测名额有副作用）。
	cand.healthChecked = true
	return cand
}

// ---- 纯函数与聚合 ----

// dispatchIntSet 整数切片转集合。
func dispatchIntSet(ids []int) map[int]bool {
	out := make(map[int]bool, len(ids))
	for _, id := range ids {
		if id > 0 {
			out[id] = true
		}
	}
	return out
}

// dispatchMapIntOr 读 map 整型字段，缺失/nil 时返回默认值。
func dispatchMapIntOr(m map[string]any, key string, def int) int {
	if m == nil {
		return def
	}
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	return intOf(m, key)
}

// AggregateExcludedReasons 聚合排除原因摘要（按次数降序、原因名升序），空列表返回 unknown。
func AggregateExcludedReasons(excluded []DispatchExcluded) string {
	if len(excluded) == 0 {
		return "unknown"
	}
	counts := map[string]int{}
	for _, e := range excluded {
		counts[e.Reason]++
	}
	reasons := make([]string, 0, len(counts))
	for r := range counts {
		reasons = append(reasons, r)
	}
	sort.Slice(reasons, func(i, j int) bool {
		if counts[reasons[i]] != counts[reasons[j]] {
			return counts[reasons[i]] > counts[reasons[j]]
		}
		return reasons[i] < reasons[j]
	})
	parts := make([]string, 0, len(reasons))
	for _, r := range reasons {
		parts = append(parts, r+"×"+Itoa(counts[r]))
	}
	return strings.Join(parts, ",")
}

// App 侧 nil 安全包装（测试/未初始化 App 不 panic、不误判）。
func (a *App) dispatchSourceCooldown(sourceID int) bool {
	if a == nil || sourceID <= 0 || a.Redis == nil || a.l1 == nil {
		return false
	}
	return a.SourceCooldownActive(sourceID)
}

func (a *App) dispatchSourceRateLimited(sourceID int, model string) bool {
	if a == nil || sourceID <= 0 || a.Cfg == nil || a.Redis == nil {
		return false
	}
	return a.SourceRateLimited(sourceID, model)
}
