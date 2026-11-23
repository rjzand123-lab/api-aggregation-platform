// 思考意图（thinking intent）的统一语义层
//
// 为什么需要这一层（2026-11-23 实测结论）：
// 客户端与上游对「思考」的表达方式完全不统一，而网关此前把它们当成
// 一堆互不相关的字段名原样透传，导致语义彻底失效。实测（deepseek-flash，
// 六种「不思考」表达全部失败）：
//
//	客户端表达                          实际结果
//	不传思考字段                        上游仍思考
//	reasoning_effort: "none"            上游仍思考
//	reasoning_effort: "off"             上游仍思考
//	enable_thinking: false              上游仍思考
//	preserve_thinking: false            上游仍思考
//	thinking: {type:"disabled"}         某源直接 400
//
// 根因不是「字段名不匹配」，而是**缺失语义中间层**：
//   - 客户端说「不要思考」的方式有 N 种（reasoning_effort=none / thinking.type=disabled
//     / enable_thinking=false / preserve_thinking=false …）
//   - 上游接受「不要思考」的方式也有 M 种，且**各源不同**
//   - 而 N 与 M 没有任何对应关系，原样透传等于把 A 方言扔给只懂 B 方言的上游
//
// 更危险的是「静默错误」：字段被上游忽略时不会报错，请求照常 200，
// 但客户端要「不思考」却拿到了思考结果、要「深度思考」却拿到浅思考——
// 代码质量、token 成本、响应延迟全部悄悄走偏，比直接 400 更难发现。
//
// 因此本文件定义唯一的中间语义，流程变为：
//
//	客户端字段（N 种表达）
//	   ↓ ParseClientIntent  ← 归一化，只关心「用户到底想要什么」
//	ThinkingIntent（网关内部唯一语义）
//	   ↓ RenderForUpstream  ← 按该源实际认的形态翻译
//	上游字段（M 种表达之一）
//
// 无法翻译时**明确报错**而不是静默降级——这是本项目明确的取舍：
// 宁可让客户端看到「该模型不支持关闭思考」，也不要它以为自己关掉了、
// 结果拿到与被预期相反的思考行为。
package app

import (
	"strings"
)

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
	EffortNone   Effort = "none"
	EffortLow    Effort = "low"
	EffortMedium Effort = "medium"
	EffortHigh   Effort = "high"
	EffortXHigh  Effort = "xhigh"
	EffortEmpty  Effort = ""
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

// IsZero 是否「客户端完全没提思考」
func (ti ThinkingIntent) IsZero() bool {
	return ti.Want == ThinkUnspecified && ti.Effort == EffortEmpty && ti.Budget == 0
}

// effortFromString 统一各家的强度写法到本站档位
//
// 覆盖实测见到的各家方言：
//
//	none/disabled/false/off/0  → 关闭（返回 ok=false 由调用方转成 ThinkOff）
//	minimal/light/min/low      → low
//	medium/mid                 → medium
//	high                       → high
//	max/maximum/xhigh/extra_high/absolute → xhigh
func effortFromString(raw string) (Effort, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "auto", "default":
		return EffortEmpty, false
	case "none", "off", "disabled", "false", "0", "no", "never":
		return EffortNone, true
	case "minimal", "light", "min", "minimum", "low":
		return EffortLow, true
	case "medium", "mid", "normal", "standard":
		return EffortMedium, true
	case "high":
		return EffortHigh, true
	case "max", "maximum", "xhigh", "extra_high", "extrahigh", "absolute", "highest":
		return EffortXHigh, true
	}
	return EffortEmpty, false
}

// ParseClientIntent 从客户端请求体解析出统一思考意图
//
// 解析优先级（同一请求可能同时带多种表达，按「越明确越优先」）：
//
//  1. thinking.type          —— 最直接："enabled"/"disabled"
//  2. reasoning_effort       —— OpenAI 半标准
//  3. reasoning.effort       —— 嵌套写法（部分客户端）
//  4. enable_thinking        —— 布尔（通义/部分中转）
//  5. preserve_thinking      —— 布尔（宝塔 Agent 等；false 视为不思考）
//  6. thinking.budget_tokens / thinking_token_budget —— 只带预算
//
// 冲突时以靠前者为准，并记录 Source 便于排查「为什么这次没关掉思考」。
func ParseClientIntent(body map[string]any) ThinkingIntent {
	if body == nil {
		return ThinkingIntent{}
	}

	// 1) thinking.type —— 最明确的开关
	if th, ok := body["thinking"].(map[string]any); ok {
		if t, ok := th["type"].(string); ok {
			switch strings.ToLower(strings.TrimSpace(t)) {
			case "disabled", "none", "off":
				return ThinkingIntent{Want: ThinkOff, Effort: EffortNone, Source: "thinking.type"}
			case "enabled", "auto", "on":
				it := ThinkingIntent{Want: ThinkOn, Source: "thinking.type"}
				// thinking 里可能同时带预算
				if b := intOf(th, "budget_tokens"); b > 0 {
					it.Budget = b
				}
				return it
			}
		}
		// 只有预算没有 type：视为要思考
		if b := intOf(th, "budget_tokens"); b > 0 {
			return ThinkingIntent{Want: ThinkOn, Budget: b, Source: "thinking.budget_tokens"}
		}
	}

	// 2) reasoning_effort（OpenAI 半标准，含 none）
	if v, ok := body["reasoning_effort"]; ok {
		if s, ok := v.(string); ok {
			if e, ok := effortFromString(s); ok {
				return intentFromEffort(e, "reasoning_effort")
			}
		}
	}

	// 3) reasoning.effort —— 嵌套写法
	if r, ok := body["reasoning"].(map[string]any); ok {
		if s, ok := r["effort"].(string); ok {
			if e, ok := effortFromString(s); ok {
				return intentFromEffort(e, "reasoning.effort")
			}
		}
		if b := intOf(r, "max_tokens"); b > 0 {
			return ThinkingIntent{Want: ThinkOn, Budget: b, Source: "reasoning.max_tokens"}
		}
	}

	// 4) enable_thinking 布尔
	if v, ok := body["enable_thinking"]; ok {
		if b, ok := v.(bool); ok {
			if b {
				return ThinkingIntent{Want: ThinkOn, Source: "enable_thinking"}
			}
			return ThinkingIntent{Want: ThinkOff, Effort: EffortNone, Source: "enable_thinking"}
		}
	}

	// 5) preserve_thinking 布尔
	//
	// 语义说明：这个字段的本意是「保留思考过程」，false 表达的是
	// 「不要产出思考」。宝塔面板 Agent 用它，实测六种关思考方式里
	// 它也是被上游忽略的一员——所以必须由网关翻译成上游真正认的形态。
	if v, ok := body["preserve_thinking"]; ok {
		if b, ok := v.(bool); ok {
			if b {
				return ThinkingIntent{Want: ThinkOn, Source: "preserve_thinking"}
			}
			return ThinkingIntent{Want: ThinkOff, Effort: EffortNone, Source: "preserve_thinking"}
		}
	}

	// 6) 只给了预算
	if b := intOf(body, "thinking_token_budget"); b > 0 {
		return ThinkingIntent{Want: ThinkOn, Budget: b, Source: "thinking_token_budget"}
	}

	return ThinkingIntent{}
}

// intentFromEffort 把强度转成意图（none → ThinkOff）
func intentFromEffort(e Effort, source string) ThinkingIntent {
	if e == EffortNone {
		return ThinkingIntent{Want: ThinkOff, Effort: EffortNone, Source: source}
	}
	return ThinkingIntent{Want: ThinkOn, Effort: e, Source: source}
}

// thinkFieldForms 上游可支持的「思考」表达形态
type thinkFieldForm string

const (
	// FormThinkingObject  {"thinking":{"type":"enabled"|"disabled"|...}}（DeepSeek/Anthropic 系）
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
