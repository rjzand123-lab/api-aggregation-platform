// 反代渠道的思考档位落地：意图原样发，换算交给上游裁决后的修复链。
package app

// relayThinkEffort 把思考意图翻译成要写进请求体的档位值。
// learned 是「上游实测拒绝过关闭」的事实（只来自探测缓存）；ok=false 表示不新增字段。
func relayThinkEffort(intent ThinkingIntent, learned ThinkCapability, policy CompatPolicy) (Effort, bool) {
	if intent.Want == ThinkUnspecified {
		return EffortEmpty, false
	}
	if intent.Want == ThinkOff {
		// 只有实测学到「关不掉」时才提前降级，避免每个请求都撞一次 400。
		// 未实测的一律原样发关闭，由上游裁决——猜着降级正是改造前的 bug。
		if policy != CompatPassthrough && learned.CanDisableKnown && !learned.CanDisable && len(learned.Efforts) > 0 {
			return lowestEffort(learned.Efforts), true
		}
		return EffortNone, true
	}
	// 要思考：原样用客户端给的强度（没给才补 high）。
	// 反代上游默认多是不思考，补 high 比补 medium 更贴近「我要它想」的语义。
	want := intent.Effort
	if want == EffortEmpty {
		want = EffortHigh
	}
	return want, true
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
	EffortMinimal: 1500,
	EffortLow:     3000,
	EffortMedium:  6000,
	EffortHigh:    12000,
	EffortXHigh:   30000,
	EffortMax:     60000,
}

// applyRelayThinking 反代渠道思考处理的唯一入口
//
// 三步顺序固定：落地意图 → 按实测集合归一取值 → 去掉互斥字段。
// 改造前这三次调用被复制在 prepare_part3.go 与 attempt_build.go 两处，
// 两处注释还各说各的顺序，改一处必漏另一处。
func (a *App) applyRelayThinking(body map[string]any, src map[string]any, model string,
	intent ThinkingIntent, compat ClientKeyCompat) map[string]any {

	if body != nil {
		// 非字符串的 reasoning_effort（null / 数字）一律删掉：
		// 没有档位的正确表达是字段缺失，不是 null（上游按类型校验会 400）。
		if v, ok := body["reasoning_effort"]; ok {
			if _, isStr := v.(string); !isStr {
				nb := copyMap(body)
				delete(nb, "reasoning_effort")
				body = nb
			}
		}
	}
	body = a.applyRelayThinkTier(body, src, model, intent, compat.PolicyFor(SemThinking))
	body = a.NormalizeRelayEffort(body, src, model)
	return a.StripRelayThinkConflicts(body, src, model)
}

// workbuddyLowestEffortDisables 判断是否该按「关闭思考」下发。
// 实测（2026-12-24，source 79 workbuddy/deepseek-v4.1-flash）：只有
// thinking.type:disabled 让 reasoning_tokens=0；reasoning_effort 各档与
// thinking_token_budget 都不改变思考量（low 30、high 36）。故最低档改发开关。
// 仅客户端明确选最低档或关闭时触发，medium 及以上仍按档位下发。
func workbuddyLowestEffortDisables(intent ThinkingIntent, want Effort) bool {
	if intent.Want == ThinkOff {
		return true
	}
	return want == EffortLow || want == EffortMinimal
}

// applyRelayThinkTier 按形态落地意图：thinking 对象写预算，其余只改档位值
func (a *App) applyRelayThinkTier(body map[string]any, src map[string]any, model string,
	intent ThinkingIntent, policy CompatPolicy) map[string]any {

	if body == nil || intent.Want == ThinkUnspecified {
		return body
	}
	cap := a.ResolveThinkCapability(src, model)
	// learned 只认实测事实（Redis 探测缓存 + 库里带学习时间的记录），
	// 不含 thinking_protocol 之类的配置声明：那是「声称」，不是「测过」。
	learned := a.LearnedThinkCapability(src, model)
	want, ok := relayThinkEffort(intent, learned, policy)
	if !ok {
		return body
	}
	// workBuddy 只认开关不认档位：最低档/关闭直接发 thinking.type:disabled，
	// 并把档位字段摘掉，避免「发了 budget 却照想」的假象。
	if lowerTrim(strOf(src, "protocol")) == "workbuddy" && workbuddyLowestEffortDisables(intent, want) {
		nb := copyMap(body)
		delete(nb, "reasoning_effort")
		nb["thinking"] = map[string]any{"type": "disabled"}
		return nb
	}
	if cap.Form == FormThinkingObject {
		return applyRelayThinkObject(body, want, intent)
	}
	if cap.Form == FormEnableThinking {
		return body // 开关形态没有档位字段可写
	}
	if cur, has := body["reasoning_effort"].(string); has {
		if e, known := probeRawCanonical(cur); known && e == want {
			applyThinkBudget(body, want, intent.Budget)
			return body
		}
	}
	nb := copyMap(body)
	nb["reasoning_effort"] = string(want)
	applyThinkBudget(nb, want, intent.Budget)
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
	nb["thinking"] = th
	applyThinkBudget(nb, want, intent.Budget)
	return nb
}
