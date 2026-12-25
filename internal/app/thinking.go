// 阶段 5 统一思考参数：请求体 → ThinkingSpec → 各上游协议字段。
// 优先级：用户明确传入 > 策略限制 > 模型能力 > 管理员默认 > 上游默认；
// 任何偏离用户意图的路径都必须留 Downgrade 记录或返回 error。
package app

// ---- 常量与类型 ----

// 降级码常量：落日志与诊断时按这些取值聚合，不要在别处另造字符串。
const (
	// DowngradeEffortClamped 请求档位不在模型支持集合里，映射到了最近档位
	DowngradeEffortClamped = "effort_clamped"
	// DowngradeThinkingUnsupported 模型不支持思考/不支持关闭思考
	DowngradeThinkingUnsupported = "thinking_unsupported"
	// DowngradeBudgetClamped 思考预算被能力或策略上限钳制
	DowngradeBudgetClamped = "budget_clamped"
	// DowngradePolicyDenied 密钥/用户策略禁止该思考行为
	DowngradePolicyDenied = "policy_denied"
	// DowngradeCapUnknown 模型能力未知，按通用约定下发
	DowngradeCapUnknown = "cap_unknown"
	// DowngradeThinkingDrop 该能力无法表达，字段被丢弃（含 adaptive 不支持）
	DowngradeThinkingDrop = "thinking_drop"
)

// 能力不支持时的三种处理路径。
const (
	// UnsupportedReject 拒绝请求（返回 error），适用于「宁可失败也不猜」
	UnsupportedReject = "reject"
	// UnsupportedDowngrade 降级为可表达的最低能力并记录 Downgrade
	UnsupportedDowngrade = "downgrade"
	// UnsupportedIgnore 忽略思考字段（请求照常发出），仍要记录 Downgrade
	UnsupportedIgnore = "ignore"
)

// 上游思考协议（与 model_capabilities.thinking_protocol 列一致）
const (
	// ProtocolOpenAIReasoningEffort OpenAI Chat 的 reasoning_effort
	ProtocolOpenAIReasoningEffort = "openai_reasoning_effort"
	// ProtocolOpenAIResponses OpenAI Responses 的 reasoning 对象
	ProtocolOpenAIResponses = "openai_responses"
	// ProtocolAnthropicThinkingBudget Anthropic thinking 对象与 budget_tokens
	ProtocolAnthropicThinkingBudget = "anthropic_thinking_budget"
	// ProtocolGeminiThinkingConfig Gemini 的 thinkingConfig
	ProtocolGeminiThinkingConfig = "gemini_thinking_config"
	// ProtocolNone 不支持思考
	ProtocolNone = "none"
)

// ThinkingSpec 统一后的思考参数（与具体上游字段名无关）
type ThinkingSpec struct {
	// Mode "auto" 未指定/交给上游默认， "on" 开启，"off" 关闭
	Mode string
	// Effort "none"|"minimal"|"low"|"medium"|"high"|"xhigh"|"max"，空=未指定
	Effort string
	// BudgetTokens 思考 token 预算，0=未指定
	BudgetTokens int
	// Adaptive 是否请求自适应思考（仅能力/协议支持时生效）
	Adaptive bool
	// Source 该结论来自哪里：user|key_policy|model_cap|admin_default|upstream_default
	Source string
	// RequestedByUser 客户端是否明确表达了思考意图
	RequestedByUser bool
	// Applied 该思考参数是否会被渲染成上游字段
	Applied bool
	// DowngradeNote 降级说明（非空说明偏离了用户原始意图）
	DowngradeNote string
}

// ThinkingPolicy 策略与默认值（来自密钥兼容策略、管理员配置、请求预算）
type ThinkingPolicy struct {
	// Deny 禁止使用思考（策略硬限制，可覆盖用户意图）
	Deny bool
	// AllowEfforts 允许的档位白名单（空=不限）
	AllowEfforts []string
	// MaxBudget 允许的思考预算上限（0=不限）
	MaxBudget int
	// CtxBudget 请求级可用预算上限（来自上下文预算中心，0=不限）
	CtxBudget int
	// DefaultMode 管理员默认模式："auto"|"on"| "off"
	DefaultMode string
	// DefaultEffort 管理员默认档位
	DefaultEffort string
	// DefaultBudget 管理员默认预算
	DefaultBudget int
	// UpstreamDefaultMode 上游默认模式（仅当管理员默认也不存在时使用）
	UpstreamDefaultMode string
	// OnUnsupported 能力不支持时的处理路径：reject|downgrade|ignore
	OnUnsupported string
}

// Downgrade 降级记录（落日志/诊断，供上层决定提示或拒绝）
type Downgrade struct {
	// Code 降级码，取值见 Downgrade* 常量
	Code string
	// Note 中文说明
	Note string
	// Active 是否发生了降级（true 时调用方必须处理或记录）
	Active bool
}

// ---- 策略映射 ----

// ThinkingPolicyFromCompat 密钥兼容策略 → 思考策略的「不支持时三路」映射
// （与原 applyCompatPolicy 一致：passthrough=ignore、ensure=downgrade、
// convert_only=reject）。
func ThinkingPolicyFromCompat(p CompatPolicy) ThinkingPolicy {
	switch p {
	case CompatPassthrough:
		return ThinkingPolicy{OnUnsupported: UnsupportedIgnore}
	case CompatEnsure:
		return ThinkingPolicy{OnUnsupported: UnsupportedDowngrade}
	default:
		return ThinkingPolicy{OnUnsupported: UnsupportedReject}
	}
}

// unsupportedPath 当前策略下的「不支持」处理路径（缺省 reject）
func (p ThinkingPolicy) unsupportedPath() string {
	switch p.OnUnsupported {
	case UnsupportedReject, UnsupportedDowngrade, UnsupportedIgnore:
		return p.OnUnsupported
	}
	return UnsupportedReject
}

// ---- 与现有能力/策略层对接 ----

// ThinkingCaps 取某源/模型的统一思考能力。
//
// 数据来源优先 model_capabilities 表（阶段 5 能力中心），缺表/缺行时
// 回退既有 ResolveThinkCapability（Redis 探测缓存 → effort_json → 源配置）。
func (a *App) ThinkingCaps(src map[string]any, model string) ModelCaps {
	sid := intOf(src, "id")
	real := a.CapabilityModelNameFor(src, model)
	if table := a.modelCapabilitiesAll(); table != nil {
		if row, ok := table[modelCapKey(sid, real)]; ok {
			return capsFromModelCapsRow(row)
		}
	}
	cap := a.ResolveThinkCapability(src, model)
	if !cap.Known() {
		return ModelCaps{}
	}
	caps := ModelCaps{
		Known:            true,
		SupportsThinking: !cap.Unsupported(),
		CanDisable:       cap.CanDisable,
		Efforts:          make([]string, 0, len(cap.Efforts)),
	}
	for _, e := range cap.Efforts {
		if s := normalizeSpecEffort(string(e)); s != "" {
			caps.Efforts = append(caps.Efforts, s)
		}
	}
	switch cap.Form {
	case FormReasoningEffort:
		caps.Protocol = ProtocolOpenAIReasoningEffort
	case FormThinkingObject:
		caps.Protocol = ProtocolAnthropicThinkingBudget
	case FormEnableThinking:
		caps.Protocol = string(FormEnableThinking)
	case FormNone:
		caps.Protocol = ProtocolNone
	}
	return caps
}

// ThinkingPolicyFor 从密钥兼容策略与管理员配置提取思考策略。
//
// contextBudget 为请求级可用思考预算上限（来自上下文预算中心），0 表示不限。
// 管理员默认来自源的 thinking_mode 配置（ThinkingModeOn/Off），未设置则 auto。
func (a *App) ThinkingPolicyFor(src map[string]any, compat ClientKeyCompat, contextBudget int) ThinkingPolicy {
	policy := ThinkingPolicyFromCompat(compat.PolicyFor(SemThinking))
	policy.CtxBudget = contextBudget
	switch intOf(src, "thinking_mode") {
	case ThinkingModeOn:
		policy.DefaultMode = "on"
	case ThinkingModeOff:
		policy.DefaultMode = "off"
	}
	return policy
}
