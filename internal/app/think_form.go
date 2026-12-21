// 思考字段形态（上游用哪种字段表达「思考」）
//
// 各家写法不同，网关只认这四种：把差异收敛在这里，
// 渲染（thinking_render.go）与探测（thinking_probe.go）都引用本文件。
package app

// thinkFieldForm 上游可支持的「思考」表达形态
type thinkFieldForm string

const (
	// FormThinkingObject  {"thinking":{"type":"enabled"|"disabled"|...}}
	// DeepSeek / Anthropic 系常见
	FormThinkingObject thinkFieldForm = "thinking_object"
	// FormReasoningEffort {"reasoning_effort":"none"|"low"|...}（OpenAI 系）
	FormReasoningEffort thinkFieldForm = "reasoning_effort"
	// FormEnableThinking {"enable_thinking":true|false}（通义/部分中转）
	FormEnableThinking thinkFieldForm = "enable_thinking"
	// FormNone 该上游不支持关闭/调节思考，只能吃默认
	FormNone thinkFieldForm = "none"
)

// DetectFormFromBody 从「客户端原始字段」推断该源习惯的形态
//
// 仅用于**自动探测失败时的启发式兜底**，不是权威依据。
// 权威依据来自探测结果（见 ThinkCapability）。
func DetectFormFromBody(body map[string]any) thinkFieldForm {
	if _, ok := body["thinking"]; ok {
		return FormThinkingObject
	}
	if _, ok := body["reasoning_effort"]; ok {
		return FormReasoningEffort
	}
	if _, ok := body["enable_thinking"]; ok {
		return FormEnableThinking
	}
	return FormNone
}

// ThinkWant 客户端对思考的意图（中间语义，与任何具体字段名解耦）
type ThinkWant int

const (
	// ThinkUnspecified 客户端没提思考：网关不做任何干预，交给上游默认。
	//
	// 为什么默认是「不干预」而不是「统一关掉」：线上各源默认行为不同
	// （多数开启、少数关闭），强行统一会突然改变所有现有用户的行为。
	ThinkUnspecified ThinkWant = iota
	// ThinkOff 明确要求不思考
	ThinkOff
	// ThinkOn 明确要求思考（强度由 Effort 给出）
	ThinkOn
)

// Effort 思考强度（与 OpenAI reasoning_effort 对齐，空表示未指定）
type Effort string

const (
	EffortNone    Effort = "none"
	EffortMinimal Effort = "minimal"
	EffortLow     Effort = "low"
	EffortMedium  Effort = "medium"
	EffortHigh    Effort = "high"
	EffortXHigh   Effort = "xhigh"
	EffortMax     Effort = "max"
	EffortEmpty   Effort = ""
)

// ThinkingIntent 网关内部的唯一思考语义
type ThinkingIntent struct {
	Want   ThinkWant
	Effort Effort
	// Budget 思考 token 预算（客户端给了才用；0 表示未指定）
	Budget int
	// Source 该意图由哪种客户端表达解析而来（诊断用，落日志便于排查）
	Source string
}
