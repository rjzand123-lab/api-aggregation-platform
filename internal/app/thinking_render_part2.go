// 本文件由 thinking_render.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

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
