// 阶段 5 统一思考参数解析：客户端方言 → ThinkingSpec 并与策略/能力约束对齐。
package app

import (
	"errors"
	"strings"
)

// ---- 解析主流程 ----

// ParseThinkingSpec 把客户端原始请求体解析成统一思考参数。
//
// raw 是客户端请求体（可含 thinking/reasoning_effort/reasoning/enable_thinking
// 等方言）；policy 是上层策略与默认值；caps 是模型思考能力。
func ParseThinkingSpec(raw map[string]any, policy ThinkingPolicy, caps ModelCaps) ThinkingSpec {
	intent := ParseClientIntent(raw)
	spec := ThinkingSpec{Mode: "auto"}

	// 1) 用户明确表达 > 管理员默认 > 上游默认
	switch {
	case intent.Want == ThinkOn:
		spec.Mode = "on"
		spec.Source = "user"
		spec.RequestedByUser = true
		spec.Effort = string(intent.Effort)
		spec.BudgetTokens = intent.Budget
	case intent.Want == ThinkOff:
		spec.Mode = "off"
		spec.Source = "user"
		spec.RequestedByUser = true
		spec.Effort = string(EffortNone)
		spec.BudgetTokens = intent.Budget
	default:
		if m := normalizeThinkMode(policy.DefaultMode); m != "auto" {
			spec.Mode = m
			spec.Source = "admin_default"
			spec.Effort = string(effortOrEmpty(policy.DefaultEffort))
			spec.BudgetTokens = policy.DefaultBudget
		} else if m := normalizeThinkMode(policy.UpstreamDefaultMode); m != "auto" {
			spec.Mode = m
			spec.Source = "upstream_default"
		}
	}
	spec.Adaptive = parseAdaptive(raw)
	// adaptive 本身也是「要思考」的表达：客户端只写 thinking.type=adaptive
	// 时 ParseClientIntent 认不出（它不是 enabled/disabled），这里补上用户意图。
	if spec.Adaptive && spec.Mode == "auto" && intent.Want == ThinkUnspecified {
		spec.Mode = "on"
		spec.Source = "user"
		spec.RequestedByUser = true
	}

	// 2) 策略禁止：覆盖用户意图，但必须留痕
	if policy.Deny {
		if spec.Mode == "on" {
			spec.Mode = "off"
			spec.Effort = string(EffortNone)
			spec.BudgetTokens = 0
			spec.DowngradeNote = "策略禁止思考（policy_denied）"
		}
		if spec.Mode == "off" && spec.RequestedByUser {
			spec.Applied = false
		}
		return spec
	}

	// 3) 模型能力限制：明确不支持的模型按策略三路处理
	if capsKnownUnsupported(caps) {
		return applyUnsupportedCaps(spec, policy, "模型不支持思考")
	}

	// 未指定且没有默认注入：不渲染任何字段
	if spec.Mode == "auto" {
		spec.Applied = false
		return spec
	}

	// 4) 档位归一
	spec.Effort = normalizeSpecEffort(spec.Effort)
	if spec.Mode == "on" && (spec.Effort == "" || spec.Effort == string(EffortNone)) {
		spec.Effort = string(EffortMedium)
	}
	if spec.Mode == "off" {
		spec.Effort = string(EffortNone)
	}

	// 5) 策略档位白名单（策略限制高于能力限制）
	if len(policy.AllowEfforts) > 0 && spec.Mode == "on" {
		if !effortAllowed(policy.AllowEfforts, spec.Effort) {
			spec.DowngradeNote = "策略不允许档位 " + spec.Effort + "（policy_denied）"
			spec.Effort = nearestEffortFromStrings(policy.AllowEfforts, spec.Effort)
			if spec.Effort == string(EffortNone) {
				spec.Mode = "off"
			}
		}
	}

	// 6) 模型能力档位钳制：不在支持集合 → 最近档位并记 effort_clamped
	if len(caps.Efforts) > 0 && spec.Mode == "on" {
		if !effortSupportedStrings(caps.Efforts, spec.Effort) && spec.Effort != string(EffortNone) {
			got := nearestEffortFromStrings(caps.Efforts, spec.Effort)
			if got != spec.Effort {
				if spec.DowngradeNote == "" {
					spec.DowngradeNote = "档位 " + spec.Effort + " 不受支持，已映射为 " + got + "（effort_clamped）"
				}
				spec.Effort = got
			}
		}
	}

	// 7) 关不掉思考的能力：off 按策略三路处理（与 thinkingDisableBlocked 呼应）
	if spec.Mode == "off" && caps.Known && !caps.CanDisable {
		if policy.unsupportedPath() == UnsupportedDowngrade {
			// 降级路径：落该能力支持的最低思考档（排除 none），并留降级记录
			list := make([]string, 0, len(caps.Efforts))
			for _, e := range caps.Efforts {
				if normalizeSpecEffort(e) != string(EffortNone) {
					list = append(list, e)
				}
			}
			if len(list) > 0 {
				spec.Mode = "on"
				spec.Effort = nearestEffortFromStrings(list, string(EffortLow))
				spec.Applied = true
				spec.DowngradeNote = "模型不支持关闭思考，已降级为最低档 " + spec.Effort + "（thinking_unsupported）"
				return spec
			}
		}
		return applyUnsupportedCaps(spec, policy, "模型不支持关闭思考")
	}

	// 8) 预算：负值钳为 0；预算只受显式值/能力/策略上限约束，不随输入上下文增长
	if spec.BudgetTokens < 0 {
		spec.BudgetTokens = 0
	}
	if spec.Mode == "on" {
		spec.BudgetTokens = clampSpecBudget(spec.BudgetTokens, caps, policy, &spec)
	}

	// 9) adaptive 仅在能力/协议支持时生效，否则记录降级
	if spec.Adaptive && !adaptiveSupported(caps) {
		spec.Adaptive = false
		if spec.DowngradeNote == "" {
			spec.DowngradeNote = "能力或协议不支持 adaptive，已按固定档位处理（thinking_drop）"
		}
	}

	// 10) 能力未知：不拒绝，按通用约定下发并留 cap_unknown
	if !caps.Known && caps.Protocol == "" {
		spec.Applied = spec.Mode != "auto"
		if spec.DowngradeNote == "" {
			spec.DowngradeNote = "模型思考能力未知，按通用约定处理（cap_unknown）"
		}
		return spec
	}

	spec.Applied = spec.Mode != "auto"
	return spec
}

// applyUnsupportedCaps 能力不支持时的三路处理
func applyUnsupportedCaps(spec ThinkingSpec, policy ThinkingPolicy, reason string) ThinkingSpec {
	switch policy.unsupportedPath() {
	case UnsupportedIgnore:
		spec.Mode = "auto"
		spec.Effort = ""
		spec.BudgetTokens = 0
		spec.Applied = false
		spec.DowngradeNote = reason + "，已忽略思考字段（thinking_unsupported）"
	case UnsupportedDowngrade:
		spec.Mode = "auto"
		spec.Effort = ""
		spec.BudgetTokens = 0
		spec.Applied = false
		spec.DowngradeNote = reason + "，已降级为不发送思考字段（thinking_unsupported）"
	default:
		spec.Applied = false
		spec.DowngradeNote = reason + "，按策略拒绝请求（thinking_unsupported）"
	}
	return spec
}

// ---- 能力判定 ----

// capsKnownUnsupported 能力已明确且不支持思考
func capsKnownUnsupported(caps ModelCaps) bool {
	if caps.SupportsThinking {
		return false
	}
	if caps.Protocol == ProtocolNone || caps.Protocol == string(FormNone) {
		return true
	}
	return caps.Known && !caps.SupportsThinking
}

// adaptiveSupported adaptive 仅 Gemini 系思考配置支持
func adaptiveSupported(caps ModelCaps) bool {
	return caps.Protocol == ProtocolGeminiThinkingConfig
}

// ---- 档位与预算工具 ----

// normalizeThinkMode 统一模式写法；非法值返回 "auto"
func normalizeThinkMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "on", "enabled", "true":
		return "on"
	case "off", "disabled", "false":
		return "off"
	}
	return "auto"
}

// effortOrEmpty 解析档位字符串；无法识别返回空
func effortOrEmpty(raw string) Effort {
	if e, ok := effortFromString(raw); ok {
		return e
	}
	if e, ok := probeRawCanonical(raw); ok {
		return e
	}
	return EffortEmpty
}

// normalizeSpecEffort 把档位统一成网关标准档位；空串保持空
func normalizeSpecEffort(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if e, ok := effortFromString(raw); ok {
		return string(e)
	}
	if e, ok := probeRawCanonical(raw); ok {
		return string(e)
	}
	return ""
}

// effortAllowed 档位是否在白名单/支持集合里
func effortAllowed(list []string, want string) bool {
	for _, e := range list {
		if normalizeSpecEffort(e) == want {
			return true
		}
	}
	return false
}

// effortSupportedStrings string 形式的档位集合是否包含 want
func effortSupportedStrings(list []string, want string) bool {
	return effortAllowed(list, want)
}

// nearestEffortFromStrings 在 string 档位集合里取与目标最近的档位
func nearestEffortFromStrings(list []string, want string) string {
	if len(list) == 0 {
		return want
	}
	effs := make([]Effort, 0, len(list))
	for _, s := range list {
		if e := normalizeSpecEffort(s); e != "" {
			effs = append(effs, Effort(e))
		}
	}
	if len(effs) == 0 {
		return want
	}
	return string(nearestEffort(effs, Effort(normalizeSpecEffort(want))))
}

// clampSpecBudget 按能力/策略上限钳制预算，超限记 budget_clamped
func clampSpecBudget(budget int, caps ModelCaps, policy ThinkingPolicy, spec *ThinkingSpec) int {
	if budget <= 0 {
		return budget
	}
	limit := 0
	if policy.MaxBudget > 0 {
		limit = policy.MaxBudget
	}
	if policy.CtxBudget > 0 && (limit == 0 || policy.CtxBudget < limit) {
		limit = policy.CtxBudget
	}
	if maxOut := capsEffectiveMaxOutput(caps); maxOut > 0 && (limit == 0 || maxOut < limit) {
		limit = maxOut
	}
	if limit > 0 && budget > limit {
		if spec != nil && spec.DowngradeNote == "" {
			spec.DowngradeNote = "思考预算超出上限，已钳制为允许值（budget_clamped）"
		}
		return limit
	}
	return budget
}

// capsEffectiveMaxOutput 取模型最大输出上限：MaxOutputTokens 优先，回退 MaxOutputLength
func capsEffectiveMaxOutput(caps ModelCaps) int {
	if caps.MaxOutputTokens > 0 {
		return caps.MaxOutputTokens
	}
	return caps.MaxOutputLength
}

// ---- adaptive 与降级记录 ----

// parseAdaptive 读取客户端 adaptive 表达
func parseAdaptive(raw map[string]any) bool {
	if raw == nil {
		return false
	}
	if th, ok := raw["thinking"].(map[string]any); ok {
		if v, ok := th["adaptive"].(bool); ok && v {
			return true
		}
		if s, ok := th["type"].(string); ok && strings.EqualFold(strings.TrimSpace(s), "adaptive") {
			return true
		}
	}
	if r, ok := raw["reasoning"].(map[string]any); ok {
		if v, ok := r["adaptive"].(bool); ok && v {
			return true
		}
	}
	return false
}

// downgradeFor 依据 spec 生成降级记录（供渲染层统一落日志）
func downgradeFor(spec ThinkingSpec) Downgrade {
	note := spec.DowngradeNote
	code := ""
	for _, c := range []string{
		DowngradePolicyDenied, DowngradeThinkingUnsupported, DowngradeBudgetClamped,
		DowngradeEffortClamped, DowngradeThinkingDrop, DowngradeCapUnknown,
	} {
		if strings.Contains(note, c) {
			code = c
			break
		}
	}
	if code == "" && spec.Mode != "auto" && !spec.Applied {
		code = DowngradeThinkingDrop
	}
	return Downgrade{Code: code, Note: note, Active: code != "" || note != ""}
}

// renderError 构造拒绝请求时的错误
func renderError(spec ThinkingSpec) error {
	if spec.DowngradeNote == "" {
		return errors.New(DowngradeThinkingUnsupported)
	}
	return errors.New(spec.DowngradeNote)
}
