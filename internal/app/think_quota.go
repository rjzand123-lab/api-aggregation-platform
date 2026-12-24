// 按思考档位下发思考预算：档位额度来自 relayThinkBudget（唯一来源）。
package app

// thinkBudgetFor 档位额度与客户端显式预算取更小值；未给档位只认显式预算。
func thinkBudgetFor(effort Effort, clientBudget int) int {
	limit := 0
	if effort != EffortEmpty && effort != EffortNone {
		limit = relayThinkBudget[effort]
	}
	if clientBudget > 0 && (limit == 0 || clientBudget < limit) {
		limit = clientBudget
	}
	return limit
}

// applyThinkBudget 按档位给请求体下发思考预算，覆盖所有上游。
// thinking 对象已存在时写 budget_tokens（Anthropic 系）；
// 其余形态加一个纯额度字段 thinking_token_budget，不新造思考开关字段——
// 给不认 thinking 的源平白加上它会立刻 400。
func applyThinkBudget(body map[string]any, effort Effort, budget int) {
	if body == nil || effort == EffortEmpty || effort == EffortNone {
		return
	}
	b := thinkBudgetFor(effort, budget)
	if b <= 0 {
		return
	}
	th, ok := body["thinking"].(map[string]any)
	if ok {
		th["budget_tokens"] = b
	}
	body["thinking_token_budget"] = b
}

// thinkBudgetOf 读取已下发的思考预算（Trae 等私有协议重建 payload 时透传用）。
// thinking 对象里的 budget_tokens 优先，其次顶层 thinking_token_budget。
func thinkBudgetOf(body map[string]any) int {
	if body == nil {
		return 0
	}
	if th, ok := body["thinking"].(map[string]any); ok {
		if b := intOf(th, "budget_tokens"); b > 0 {
			return b
		}
	}
	if b := intOf(body, "thinking_token_budget"); b > 0 {
		return b
	}
	return 0
}

// copyThinkBudget 把已算好的预算原样复制到私有协议 payload（不存在不写）。
func copyThinkBudget(dst, src map[string]any) {
	if dst == nil {
		return
	}
	if b := thinkBudgetOf(src); b > 0 {
		dst["thinking_token_budget"] = b
	}
}
