// 豆包：模型与档位参数的映射（从 doubao_body.go 拆出）。
//
// 这一段是协议里类型最混乱的地方——同一个 reasoning_effort 在三处
// 分别是数字、数字字符串、档位名，改错一处就静默退化。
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

// doubaoTaskModelPrefixes 任务模式模型的 key 前缀
//
// 网页菜单里的第三方模型（DeepSeek / Kimi / GLM）key 形如
// "person-deepseek-v4-pro-ga-260813"，它们同样是**任务模式**：菜单的
// default_mode 是 3，与 5 / 9 / seed-lite-7b 同一档。
//
// 为什么必须在这里判定而不能只靠白名单：菜单会不断加新第三方模型，
// 逐个登记必然漏（漏了就会按对话形态发请求，agent_mode=2 + mode_id="1"，
// 上游照样回 200，只是走错模式——没有任何错误可查）。
// 前缀是稳定的，模型名不是。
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

// doubaoReasoningWire 把档位名/数字统一成上游 wire 数值
//
// 实测三档：低=3、中=4、高=5（默认高）。xhigh=6 / max=7 仅菜单声明、
// 未实测，照样透传——不实测就不该假装知道它无效。
func doubaoReasoningWire(v any) int {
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
	return 5 // 默认「高」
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
