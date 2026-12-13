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

// doubaoReasoningWire 档位名/数字 → 上游数值（3低 4中 5高 6极高 7最高 8自动）。
// 未指定时用 def（该模型默认档）；「自动」「Lite」默认 8，硬发 5 会让自动选档失效。
func doubaoReasoningWire(v any, def int) int {
	switch x := v.(type) {
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "low", "低":
			return 3
		case "mid", "medium", "中":
			return 4
		case "high", "高":
			return 5
		case "xhigh", "极高":
			return 6
		case "max", "最高":
			return 7
		case "auto", "自动":
			return 8
		}
		if n := firstInt(map[string]any{"v": x}, "v"); n >= 3 && n <= 8 {
			return n
		}
	case float64:
		if n := int(x); n >= 3 && n <= 8 {
			return n
		}
	case int:
		if x >= 3 && x <= 8 {
			return x
		}
	}
	if def >= 3 && def <= 8 {
		return def
	}
	return 5 // 未知模型回落「高」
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
	case 8:
		return "auto"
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
	out := map[string]any{"input_token_limit": "256k"}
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
