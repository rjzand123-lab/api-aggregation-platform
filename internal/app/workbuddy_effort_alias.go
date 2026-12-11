// WorkBuddy 思考档位换名（网关对外档位 → 上游真实档位名）。
//
// 为什么需要换名（2026-12-11 实测）：
//
// 本站对外声明的是 low / medium / high / xhigh 四档（见 model_meta.effort_json），
// 但 WorkBuddy 上游只认 low / medium / high / **max**，没有 xhigh 这个值。
// 同一道题的思考量（completion_tokens_details.reasoning_tokens）实测：
//
//	low   42 ~ 52
//	medium 88
//	high  111 ~ 187
//	max   158 ~ 457
//	xhigh 68 ~ 83      ← 比 high 还少
//
// xhigh 不会被拒绝（上游静默按默认档处理），所以从响应里看不出任何异常；
// 但用户选「最高档」实际拿到的是接近最低档的效果。这是静默错误，
// 比直接 400 更难发现，正是本项目一贯要消除的那类缺陷。
//
// 只换 xhigh 一个：其余三档上游本来就认，多改一个字都是风险。
//
// 关联：workbuddy_part3.go（WorkBuddyPrepareBody 调用点）、
// think_form.go（Effort 常量）、effort.go（model_meta.effort_json 的对外声明）。
package app

import "strings"

// workbuddyEffortAlias 网关对外档位 → 上游真实档位名
var workbuddyEffortAlias = map[string]string{
	string(EffortXHigh): "max",
}

// workbuddyNormalizeEffort 把 reasoning_effort 的取值换成上游认的写法
//
// 只改取值，不改字段形态、不增删字段。不认识的值原样留着，交给上游自己拒绝
// （乱填值上游回 400，比网关替它猜一个更诚实）。
func workbuddyNormalizeEffort(body map[string]any) {
	raw, ok := body["reasoning_effort"].(string)
	if !ok {
		return
	}
	if to, ok := workbuddyEffortAlias[strings.ToLower(strings.TrimSpace(raw))]; ok {
		body["reasoning_effort"] = to
	}
}
