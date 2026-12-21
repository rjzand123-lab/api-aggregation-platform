// 思考意图（thinking intent）的统一语义层：客户端 N 种表达 → 唯一意图 → 上游 M 种表达。
//
// 缺这一层时字段被上游静默忽略，请求照常 200，但「要关闭却思考、要深度却浅思」不会报错。
// 决策记录（2026-11-23 六种关闭方言实测、为何选择明确报错而非静默降级）见提交说明与知识库。
package app

import (
	"strings"
)

// IsZero 是否「客户端完全没提思考」
func (ti ThinkingIntent) IsZero() bool {
	return ti.Want == ThinkUnspecified && ti.Effort == EffortEmpty && ti.Budget == 0
}

// effortFromString 统一各家的强度写法到本站档位（方言清单见知识库卡片）。
func effortFromString(raw string) (Effort, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "auto", "default":
		return EffortEmpty, false
	case "none", "off", "disabled", "false", "0", "no", "never":
		return EffortNone, true
	case "minimal":
		return EffortMinimal, true
	case "light", "min", "minimum", "low":
		return EffortLow, true
	case "medium", "mid", "normal", "standard":
		return EffortMedium, true
	case "high":
		return EffortHigh, true
	case "xhigh", "extra_high", "extrahigh":
		return EffortXHigh, true
	case "max", "maximum", "absolute", "highest":
		return EffortMax, true
	}
	return EffortEmpty, false
}

// ParseClientIntent 从客户端请求体解析出统一思考意图。
// 优先级：thinking.type ← reasoning_effort ← reasoning.effort ← enable_thinking
// ← preserve_thinking ← 只带预算；冲突以靠前者为准，Source 记录命中方言。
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
				// 开关与强度是两个维度：早期实现取到本分支就 return，
				// 把同请求里的 reasoning_effort 丢掉，下游当成「未指定」补 high。
				if e, src := clientEffortLevel(body); e != EffortEmpty {
					it.Effort = e
					it.Source = "thinking.type+" + src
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

// clientEffortLevel 只解析「强度」这一维（不含开关语义）。
// 返回 EffortEmpty = 没给强度；none 属开关维度，不在这里返回，避免矛盾组合。
func clientEffortLevel(body map[string]any) (Effort, string) {
	if s, ok := body["reasoning_effort"].(string); ok {
		if e, ok := effortFromString(s); ok && e != EffortNone {
			return e, "reasoning_effort"
		}
	}
	if r, ok := body["reasoning"].(map[string]any); ok {
		if s, ok := r["effort"].(string); ok {
			if e, ok := effortFromString(s); ok && e != EffortNone {
				return e, "reasoning.effort"
			}
		}
	}
	return EffortEmpty, ""
}

// intentFromEffort 把强度转成意图（none → ThinkOff）
func intentFromEffort(e Effort, source string) ThinkingIntent {
	if e == EffortNone {
		return ThinkingIntent{Want: ThinkOff, Effort: EffortNone, Source: source}
	}
	return ThinkingIntent{Want: ThinkOn, Effort: e, Source: source}
}
