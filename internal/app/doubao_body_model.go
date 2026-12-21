// 豆包：模型与档位参数映射。同一个 reasoning_effort 在三处分别是数字、数字字符串、档位名。
package app

import (
	"strings"
)

// doubaoTaskModels 「工作任务」模式的固定模型集合
//
// 这几个走会员付费额度，请求形态与普通对话不同（agent_mode=1、
// mode_id="3"、need_deep_think=10001）。判据是 model_item_key 本身，
// 不依赖显示名——上游菜单的显示名会改，key 不会。
var doubaoTaskModels = map[string]bool{
	"seed-lite-7b": true,
	"5":            true,
	"9":            true,
}

// doubaoTaskModelPrefixes 任务模式模型的 key 前缀（第三方 DeepSeek/Kimi/GLM 等）。
// 用前缀而非白名单：菜单不断加新模型，漏登记会走错模式且上游不报错。
var doubaoTaskModelPrefixes = []string{"person-"}

// doubaoIsTaskModel 该 model_item_key 是否走工作任务模式
func doubaoIsTaskModel(model string) bool {
	if doubaoTaskModels[model] {
		return true
	}
	for _, p := range doubaoTaskModelPrefixes {
		if strings.HasPrefix(model, p) {
			return true
		}
	}
	return false
}

// doubaoReasoningWire 档位名/数字 → 上游数值（3低 4中 5高 6极高 7最高）。
// 未指定时用 def（该模型默认档）；不同模型默认档不同（快速=3 专家=4 Pro=5）。
func doubaoReasoningWire(v any, def int) int {
	switch x := v.(type) {
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "minimal", "low", "低":
			return 3
		case "mid", "medium", "中":
			return 4
		case "high", "高":
			return 5
		case "xhigh", "极高":
			return 6
		case "max", "最高":
			return 7
		}
		if n := firstInt(map[string]any{"v": x}, "v"); n >= 3 && n <= 7 {
			return n
		}
	case float64:
		if n := int(x); n >= 3 && n <= 7 {
			return n
		}
	case int:
		if x >= 3 && x <= 7 {
			return x
		}
	}
	if def >= 3 && def <= 7 {
		return def
	}
	return 5 // 未知模型回落「高」
}

// doubaoThinkOff 客户端是否要求关闭思考
//
// 上游用 need_deep_think=0 表达关闭；网关的关闭口径复用 effortFromString
// （none/off/disabled/false/0 都算），避免两处判定不一致。
func doubaoThinkOff(v any) bool {
	s, ok := v.(string)
	if !ok {
		return false
	}
	e, known := effortFromString(s)
	return known && e == EffortNone
}

// doubaoReasoningName wire 数值 → 档位名（model_extra_params 用，仅 Lite 模型）
func doubaoReasoningName(n int) string {
	switch n {
	case 3:
		return "low"
	case 4:
		return "mid"
	case 6:
		return "xhigh"
	case 7:
		return "max"
	}
	return "high"
}

// doubaoModelExtra 任务模型的额外参数
//
// 只有任务模型有内容；seed-lite-7b 额外带 reasoning_effort，值是**档位名**
// （low/mid/high…）而不是数字——这是同一字段的第三种类型。
func doubaoModelExtra(model string, effort int) map[string]any {
	if !doubaoIsTaskModel(model) {
		return map[string]any{}
	}
	out := map[string]any{}
	switch {
	case strings.HasPrefix(model, "person-"):
		out = map[string]any{"input_token_limit": "256k", "memory_profile": "300k_230", "total_window_size": "300000"}
	case model == "seed-lite-7b":
		out = map[string]any{"input_token_limit": "256k", "memory_profile": "256k", "total_window_size": "256000"}
	default:
		out = map[string]any{"input_token_limit": "256k", "total_window_size": "256000"}
	}
	if model == "seed-lite-7b" {
		out["reasoning_effort"] = doubaoReasoningName(effort)
	}
	return out
}

// doubaoConvMode aggregate_params.conversation_mode 取值
//
//	任务模型 → "2"
//	思考开   → "1"
//	否则     → ""
func doubaoConvMode(task bool, deepThink int) string {
	if task {
		return "2"
	}
	if deepThink != DoubaoDeepThinkOff {
		return "1"
	}
	return ""
}
