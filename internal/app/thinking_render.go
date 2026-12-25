// 思考意图 → 上游字段的翻译层
// 详细决策记录已移入知识库与提交说明。
package app

import "strings"

// ThinkCapability 某个源/模型对思考的支持能力
//
// 由自动探测得出（见 ProbeThinkCapability），探测失败时回退到
// 源配置的手动设定。Zero 值表示「未知」，此时按最保守策略处理：
// 只发最通用的形态，且不声称能关闭。
type ThinkCapability struct {
	// Form 该上游接受的思考表达形态
	Form thinkFieldForm
	// CanDisable 能否显式关闭思考
	//
	// 很多上游只能「开启但不可关」，此时客户端要关闭只能报错——
	// 而不是发一个它ignore的字段假装关闭了。
	CanDisable bool
	// CanDisableKnown 上面那个 CanDisable 是「实测/配置出来的」还是「没测过」
	//
	// 零值 = 没测过。必须区分：没测过时发关闭是安全的（上游可能能关），
	// 测过且为 false 才该提前降级，否则就是改造前那个「关了还在思考」的 bug。
	CanDisableKnown bool
	// Efforts 该上游支持的强度档位（空表示不支持调档）
	Efforts []Effort
	// DefaultOn 不传思考字段时上游默认是否开启（仅用于诊断展示）
	DefaultOn bool
}

// Known 能力是否已知（探测或手动配置过）
func (c ThinkCapability) Known() bool {
	return c.Form != ""
}

// Unsupported 该源**明确**不支持思考（区别于「未知」）
// 详细决策记录已移入知识库与提交说明。
func (c ThinkCapability) Unsupported() bool {
	return c.Form == FormNone
}

// ThinkRenderResult 翻译结果
type ThinkRenderResult struct {
	// Body 翻译后的请求体（未改动时为原 body）
	Body map[string]any
	// Applied 是否改动了 body
	Applied bool
	// Reject 非空表示无法满足客户端意图，须拒绝请求
	Reject string
	// Note 诊断说明（落日志，便于回答「这次到底怎么处理的」）
	Note string
}

// thinkFields 客户端可能用来表达思考的所有顶层字段
var thinkFields = []string{
	"thinking",
	"reasoning_effort",
	"reasoning",
	"enable_thinking",
	"preserve_thinking",
	"thinking_token_budget",
	"thinking_budget",
	"return_reasoning",
	"include_reasoning",
}

// clearThinkFields 摘除所有思考类字段，返回是否真的删了东西
func clearThinkFields(body map[string]any) bool {
	changed := false
	for _, f := range thinkFields {
		if _, ok := body[f]; ok {
			delete(body, f)
			changed = true
		}
	}
	return changed
}

// ---- 合并自 thinking_render_part2.go ----

// 本文件由 thinking_render.go 按职责拆分而来（原文件超 200 行硬上限）。

// renderOff 按形态写入「关闭思考」
//
// 返回 ok=false 表示该形态无法表达关闭。
func renderOff(body map[string]any, form thinkFieldForm) (map[string]any, bool) {
	switch form {
	case FormThinkingObject:
		body["thinking"] = map[string]any{"type": "disabled"}
		return body, true
	case FormReasoningEffort:
		body["reasoning_effort"] = string(EffortNone)
		return body, true
	case FormEnableThinking:
		body["enable_thinking"] = false
		return body, true
	}
	return body, false
}

// renderOn 按形态写入「开启思考」及强度
func renderOn(body map[string]any, form thinkFieldForm, effort Effort, budget int) (map[string]any, bool) {
	switch form {
	case FormThinkingObject:
		th := map[string]any{"type": "enabled"}
		if budget > 0 {
			th["budget_tokens"] = budget
		}
		body["thinking"] = th
		// 强度另行叠加（field_baseline.go 注释明确：thinking.type 管开关，强度另行叠加）。
		// FormThinkingObject 只表达开关无法承载强度，必须同时写 reasoning_effort，
		// 否则客户端要 high 却拿到上游默认档，是覆盖面最广的变笨缺陷。
		if effort != EffortEmpty && effort != EffortMedium {
			body["reasoning_effort"] = string(effort)
		}
		return body, true
	case FormReasoningEffort:
		body["reasoning_effort"] = string(effort)
		return body, true
	case FormEnableThinking:
		body["enable_thinking"] = true
		return body, true
	}
	return body, false
}

// ---- 统一协议渲染（阶段 5） ----

// anthropicDefaultBudget 按档位给 Anthropic 思考预算默认值。
//
// Anthropic 的 thinking 必须带 budget_tokens（最小 1024），而客户端可能只给
// reasoning_effort（如 low/high）不给预算；这里按档位给出合理默认预算，
// 避免为了「带强度」把 thinking 字段丢掉导致上游照常深度思考。
var anthropicDefaultBudget = map[Effort]int{
	EffortMinimal: 1024,
	EffortLow:     2048,
	EffortMedium:  4096,
	EffortHigh:    8192,
	EffortXHigh:   16384,
	EffortMax:     32000,
}

// geminiEffortBudget Gemini 档位 → thinkingBudget 的默认映射
var geminiEffortBudget = map[Effort]int{
	EffortMinimal: 1024,
	EffortLow:     2048,
	EffortMedium:  4096,
	EffortHigh:    8192,
	EffortXHigh:   16384,
	EffortMax:     24576,
}

// RenderThinking 按模型协议把统一思考参数渲染成上游字段。
//
// 返回的 fields 只包含思考相关字段；mode=auto/被降级忽略时返回空 map。
// 策略要求拒绝（reject 路径）时返回 err，调用方必须拒绝请求而不是继续发上游。
func RenderThinking(spec ThinkingSpec, caps ModelCaps) (fields map[string]any, dg Downgrade, err error) {
	fields = map[string]any{}
	dg = downgradeFor(spec)
	if spec.Mode != "auto" && !spec.Applied && strings.Contains(spec.DowngradeNote, "拒绝请求") {
		return nil, dg, renderError(spec)
	}
	if spec.Mode == "auto" || !spec.Applied {
		return fields, dg, nil
	}

	effort := Effort(normalizeSpecEffort(spec.Effort))
	if spec.Mode == "off" {
		effort = EffortNone
	} else if effort == EffortEmpty || effort == EffortNone {
		effort = EffortMedium
	}

	switch caps.Protocol {
	case ProtocolOpenAIReasoningEffort, string(FormReasoningEffort):
		fields["reasoning_effort"] = string(effort)

	case ProtocolOpenAIResponses:
		fields["reasoning"] = map[string]any{
			"effort":  string(effort),
			"summary": "any",
		}

	case ProtocolAnthropicThinkingBudget:
		if spec.Mode == "off" {
			// Anthropic 关闭思考 = 不发 thinking 字段（省略即关）。
			// 残留字段由调用方 clearThinkFields 清掉。
			return fields, dg, nil
		}
		budget := spec.BudgetTokens
		if budget <= 0 {
			if b, ok := anthropicDefaultBudget[effort]; ok {
				budget = b
			} else {
				budget = 4096
			}
		}
		th := map[string]any{"type": "enabled", "budget_tokens": budget}
		if spec.Adaptive {
			th["type"] = "adaptive"
		}
		fields["thinking"] = th

	case ProtocolGeminiThinkingConfig:
		cfg := map[string]any{}
		if spec.Mode == "off" {
			cfg["thinkingBudget"] = 0
			fields["thinkingConfig"] = cfg
			return fields, dg, nil
		}
		if spec.Adaptive {
			cfg["thinkingBudget"] = -1
			cfg["thinkingLevel"] = "dynamic"
		} else {
			cfg["thinkingLevel"] = string(effort)
			budget := spec.BudgetTokens
			if budget <= 0 {
				if b, ok := geminiEffortBudget[effort]; ok {
					budget = b
				}
			}
			if budget > 0 {
				cfg["thinkingBudget"] = budget
			}
		}
		fields["thinkingConfig"] = cfg

	default:
		// 私有/其他协议：沿用既有形态规则（thinking_object / enable_thinking）。
		form := thinkFieldForm(caps.Protocol)
		if form == "" || form == FormNone {
			form = FormReasoningEffort
		}
		tmp := map[string]any{}
		if spec.Mode == "off" {
			if _, ok := renderOff(tmp, form); !ok {
				// 无法表达关闭：不写字段，保持「省略即默认」
				dg.Active = true
				if dg.Code == "" {
					dg.Code = DowngradeThinkingUnsupported
				}
				if dg.Note == "" {
					dg.Note = "该协议无法显式关闭思考，已省略思考字段（thinking_unsupported）"
				}
				return fields, dg, nil
			}
		} else if _, ok := renderOn(tmp, form, effort, spec.BudgetTokens); !ok {
			dg.Active = true
			if dg.Code == "" {
				dg.Code = DowngradeThinkingDrop
			}
			if dg.Note == "" {
				dg.Note = "该协议无法表达思考参数，已丢弃（thinking_drop）"
			}
			return fields, dg, nil
		}
		for k, v := range tmp {
			fields[k] = v
		}
	}

	return fields, dg, nil
}
