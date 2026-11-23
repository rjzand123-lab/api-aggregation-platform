// 思考意图 → 上游字段的翻译层
//
// 接 thinking_intent.go：那里把客户端 N 种表达归一成 ThinkingIntent，
// 本文件负责按「该源实际认的形态」翻译成上游字段。
//
// 三条铁律：
//
//  1. **不静默降级**。客户端明确要「不思考」而上游无法表达时，返回错误，
//     绝不装作成功——否则客户端以为自己关掉了，实际拿到思考结果，
//     延迟与成本都走偏，却无从察觉（比直接 400 危险得多）。
//
//  2. **未指定不干预**。客户端没提思考时一个字都不加，完全交给上游默认。
//     线上各源默认行为不同，强行统一会突然改变所有现有用户的行为。
//
//  3. **形态按源走**。同一个「不思考」，对 thinking_object 源发
//     {"type":"disabled"}，对 reasoning_effort 源发 "none"，
//     对 enable_thinking 源发 false——各说各的方言，别混着发。
package app

import (
	"strings"
)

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
	// Efforts 该上游支持的强度档位（空表示不支持调档）
	Efforts []Effort
	// DefaultOn 不传思考字段时上游默认是否开启（仅用于诊断展示）
	DefaultOn bool
}

// Known 能力是否已知（探测或手动配置过）
func (c ThinkCapability) Known() bool {
	return c.Form != "" && c.Form != FormNone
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

// RenderThinking 把统一意图翻译成该上游认识的字段
//
// 调用时机：PrepareUpstreamRequest 中，thinking 归一之后。
// 会**先清除客户端原始思考字段**，避免「翻译出来的 + 客户端原始的」同时发给上游
// （实测 moss 对多字段并存直接 400）。
func RenderThinking(body map[string]any, intent ThinkingIntent, cap ThinkCapability) ThinkRenderResult {
	res := ThinkRenderResult{Body: body}

	// 客户端没提思考：不干预，但也不必清除——客户端没发就没有字段
	if intent.Want == ThinkUnspecified && intent.Effort == EffortEmpty && intent.Budget == 0 {
		return res
	}

	// 统一先摘掉所有客户端「思考类」字段，再按目标形态重建。
	// 不摘会残留，例如客户端发 enable_thinking=false，而该源只认
	// thinking.type —— 留着 enable_thinking 就是给严格源埋 400。
	cleaned := copyMap(body)
	cleared := clearThinkFields(cleaned)

	// 意图：关闭
	if intent.Want == ThinkOff {
		if !cap.Known() {
			// 能力未知：不敢动。原样保留客户端字段（清掉的不算），
			// 让上游自己判断——这比猜一个形态更安全。
			//
			// 为什么不报错：能力未知不等于不支持，直接拒绝会让所有
			// 尚未探测的新源完全无法服务关闭思考的请求。
			res.Body = body
			res.Note = "思考能力未知（" + intent.Source + "），原样透传"
			return res
		}
		if !cap.CanDisable {
			res.Reject = "模型 " + strOf(body, "model") + " 所在渠道不支持关闭思考" +
				"（客户端通过 " + intent.Source + " 要求不思考）。" +
				"请改用支持该能力的模型，或移除该参数后重试"
			return res
		}
		cleaned, ok := renderOff(cleaned, cap.Form)
		if !ok {
			res.Reject = "模型 " + strOf(body, "model") + " 所在渠道不支持关闭思考"
			return res
		}
		res.Body = cleaned
		res.Applied = cleared || true
		res.Note = "已关闭思考（" + intent.Source + " → " + string(cap.Form) + "）"
		return res
	}

	// 意图：开启（含强度 / 预算）
	effort := intent.Effort
	if effort == EffortEmpty {
		effort = EffortMedium // 客户端只说「要思考」没给强度：给个中性档
	}
	if len(cap.Efforts) > 0 && !effortSupported(cap.Efforts, effort) {
		// 强度不支持：降级到最接近的档，并在 Note 里说明（这是可以安全降级的，
		// 因为「要思考」的核心意图仍被满足，只是强度不同）
		effort = nearestEffort(cap.Efforts, effort)
		res.Note = "思考强度已调整为 " + string(effort) + "（该渠道支持档位有限）；"
	}
	if !cap.Known() {
		// 能力未知：保留客户端原字段，不重建
		res.Body = body
		res.Note += "思考能力未知（" + intent.Source + "），原样透传"
		return res
	}
	cleaned, ok := renderOn(cleaned, cap.Form, effort, intent.Budget)
	if !ok {
		// 该上游不支持思考，但客户端要思考：这不是致命错误，
		// 上游会按自己的默认跑（通常就是不思考）。明确记 Note 供排查。
		res.Body = cleaned
		res.Applied = cleared
		res.Note += "该渠道不支持显式开启思考（" + string(cap.Form) + "），按上游默认"
		return res
	}
	res.Body = cleaned
	res.Applied = cleared || true
	res.Note += "已开启思考 effort=" + string(effort) + "（" + intent.Source + " → " + string(cap.Form) + "）"
	return res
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

// effortSupported 该档位是否在支持列表里
func effortSupported(list []Effort, e Effort) bool {
	for _, x := range list {
		if x == e {
			return true
		}
	}
	return false
}

// effortOrder 档位从低到高的排序值，用于「最接近档位」计算
func effortOrder(e Effort) int {
	switch e {
	case EffortNone:
		return 0
	case EffortLow:
		return 1
	case EffortMedium:
		return 2
	case EffortHigh:
		return 3
	case EffortXHigh:
		return 4
	}
	return 2
}

// nearestEffort 在支持列表里取与目标最接近的档位
func nearestEffort(list []Effort, want Effort) Effort {
	if len(list) == 0 {
		return want
	}
	target := effortOrder(want)
	best := list[0]
	bestDiff := absInt(effortOrder(best) - target)
	for _, e := range list[1:] {
		d := absInt(effortOrder(e) - target)
		if d < bestDiff {
			best, bestDiff = e, d
		}
	}
	return best
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// CapabilityFromConfig 从源配置推断能力（探测失败时的降级路径）
//
// 后台可给源配 thinking_protocol（存 api_sources.extra_headers 旁边太脏，
// 这里优先读 settings 之外的新列；没有配置时返回零值=未知）。
//
// form 为空时按源 protocol 猜一个最可能的（仅启发式，标注为未知更诚实）。
func CapabilityFromConfig(src map[string]any) ThinkCapability {
	if src == nil {
		return ThinkCapability{}
	}
	raw := strings.ToLower(strings.TrimSpace(strOf(src, "thinking_protocol")))
	switch raw {
	case "thinking_object":
		return ThinkCapability{Form: FormThinkingObject, CanDisable: true,
			Efforts: []Effort{EffortLow, EffortMedium, EffortHigh}}
	case "reasoning_effort":
		return ThinkCapability{Form: FormReasoningEffort, CanDisable: true,
			Efforts: []Effort{EffortNone, EffortLow, EffortMedium, EffortHigh}}
	case "enable_thinking":
		return ThinkCapability{Form: FormEnableThinking, CanDisable: true}
	case "none", "unsupported":
		return ThinkCapability{Form: FormNone}
	}
	return ThinkCapability{} // 未配置 = 未知
}
