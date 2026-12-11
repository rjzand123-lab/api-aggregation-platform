// 反代渠道的思考档位落地：把客户端意图翻成该源真正认的那一个值。
//
// 反代协议在 AdaptFields 里整体透传，思考意图统一层对它不生效；
// 此前的分支只处理「要思考」且固定写 high，关闭与低档意图被丢弃。
package app

// relayThinkEffort 把思考意图翻译成该源可发送的档位值
//
// 返回 ok=false 表示没有可发送的值（调用方保持原样，不新增字段）。
// 关闭按「该源支持的最低档」落地：上游没有关闭档时，最低档是最接近的表达。
func relayThinkEffort(intent ThinkingIntent, cap ThinkCapability) (Effort, bool) {
	if intent.Want == ThinkUnspecified {
		return EffortEmpty, false
	}
	if intent.Want == ThinkOff {
		if len(cap.Efforts) == 0 {
			return EffortNone, true
		}
		return lowestEffort(cap.Efforts), true
	}
	// 要思考但没给强度沿用 high：反代上游默认多是不思考，降到 medium 会变呆。
	want := intent.Effort
	if want == EffortEmpty {
		want = EffortHigh
	}
	if len(cap.Efforts) == 0 {
		return want, true
	}
	return nearestEffort(cap.Efforts, want), true
}

// lowestEffort 取支持列表里语义最低的一档
func lowestEffort(list []Effort) Effort {
	best := list[0]
	for _, e := range list[1:] {
		if effortOrder(e) < effortOrder(best) {
			best = e
		}
	}
	return best
}

// relayThinkBudget 各档位允许的思考 token 上限（按 257 字/秒折算等待时间）
var relayThinkBudget = map[Effort]int{
	EffortLow:    3000,
	EffortMedium: 6000,
	EffortHigh:   12000,
	EffortXHigh:  30000,
}

// applyRelayThinkTier 按形态落地意图：thinking 对象写预算，其余只改档位值
func (a *App) applyRelayThinkTier(body map[string]any, src map[string]any, model string, intent ThinkingIntent) map[string]any {
	if body == nil || intent.Want == ThinkUnspecified {
		return body
	}
	cap := a.ResolveThinkCapability(src, model)
	want, ok := relayThinkEffort(intent, cap)
	if !ok {
		return body
	}
	if cap.Form == FormThinkingObject {
		return applyRelayThinkObject(body, want, intent)
	}
	if cap.Form == FormEnableThinking {
		return body // 开关形态没有档位字段可写
	}
	if cur, has := body["reasoning_effort"].(string); has {
		if e, known := probeRawCanonical(cur); known && e == want {
			return body
		}
	}
	nb := copyMap(body)
	nb["reasoning_effort"] = string(want)
	return nb
}

// applyRelayThinkObject 按档位写 thinking 对象；关闭时只写 disabled 不带预算
func applyRelayThinkObject(body map[string]any, want Effort, intent ThinkingIntent) map[string]any {
	nb := copyMap(body)
	if intent.Want == ThinkOff {
		nb["thinking"] = map[string]any{"type": "disabled"}
		return nb
	}
	th := map[string]any{"type": "enabled"}
	if budget, ok := relayThinkBudget[want]; ok && budget > 0 {
		th["budget_tokens"] = budget
	}
	nb["thinking"] = th
	return nb
}
