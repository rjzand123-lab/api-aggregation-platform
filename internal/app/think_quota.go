// 按思考档位限制思考额度：默认档位额度来自 relayThinkBudget（唯一来源）。
package app

const thinkQuotaFinishReason = "think_quota"

// ThinkQuotaForBody 从客户端原始请求体取本次思考额度（token）。
// 客户端未要求思考时返回 0，不限制；客户端另给预算时取更小值。
func ThinkQuotaForBody(body map[string]any) int {
	intent := ParseClientIntent(body)
	if intent.Want != ThinkOn {
		return 0
	}
	return thinkBudgetFor(intent.Effort, thinkBudgetField(body))
}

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

// thinkBudgetField 客户端显式给的思考预算（各写法）。
// 不能只看 ParseClientIntent：带 reasoning_effort 时它提前返回，读不到同请求里的预算。
func thinkBudgetField(body map[string]any) int {
	if th, ok := body["thinking"].(map[string]any); ok {
		if b := intOf(th, "budget_tokens"); b > 0 {
			return b
		}
	}
	if r, ok := body["reasoning"].(map[string]any); ok {
		if b := intOf(r, "max_tokens"); b > 0 {
			return b
		}
	}
	return intOf(body, "thinking_token_budget")
}

// ThinkQuotaClientNote 思考额度到顶的客户端说明。
func ThinkQuotaClientNote(limit int) string {
	return "\n\n[网关提示] 本次思考已达到所选思考档位的额度上限（约 " +
		Itoa(limit) + " token），网关已中止继续思考以避免长时间等待。可提高思考档位或换用不思考的模型后重试。"
}
