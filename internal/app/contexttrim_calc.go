// 上下文裁剪核心（阶段 5.4）：授权后的消息裁剪与 tool 对闭合，和 context_center.go
// 的预算/授权判定分开。提前裁剪已下线，上游真报超限时才裁一次并重试（见 ctxtrim_retry.go）。
package app

// ctxWarnIfNeeded 超预算告警（只记一条，不影响放行）
func (a *App) ctxWarnIfNeeded(estTokens int, budget CtxBudget, mode int) (bool, string) {
	warnAt := a.SettingInt("context_guard_warn_tokens", 200000)
	if warnAt < 1 {
		warnAt = 1
	}
	if estTokens < warnAt {
		return false, ""
	}
	budgetTxt := "未知"
	if budget.Tokens != nil {
		budgetTxt = Itoa(*budget.Tokens)
	}
	return true, "context 告警：估算 " + Itoa(estTokens) + " token 已超阈值 " + Itoa(warnAt) +
		"（预算 " + budgetTxt + "，模式 " + Itoa(mode) + "，未裁剪）"
}

// trimMessagesForBudget 授权裁剪：从最早的非 system 消息开始删，保留最近轮次。
// 规则：system 永不删除；始终保留最新一条非 system 消息；assistant(tool_calls) 与其
// tool 结果成对保留/删除，不产生孤立 tool 消息；RemovedRanges 记录真实删除区间。
func trimMessagesForBudget(msgs []any, budgetChars int) ([]any, []MessageRange) {
	if len(msgs) == 0 {
		return msgs, nil
	}
	total := 0
	for _, m := range msgs {
		total += messageChars(m)
	}
	if budgetChars <= 0 || total <= budgetChars {
		return msgs, nil
	}

	// 所有 system 消息原位保留 + 其余按原下标记录
	used := 0
	nonSys := make([]int, 0, len(msgs))
	for i, m := range msgs {
		if msgRole(m) == "system" {
			used += messageChars(m)
			continue
		}
		nonSys = append(nonSys, i)
	}
	// 从最新往旧保留；预算装不下时停
	keep := make(map[int]bool, len(nonSys))
	for k := len(nonSys) - 1; k >= 0; k-- {
		idx := nonSys[k]
		c := messageChars(msgs[idx])
		if k < len(nonSys)-1 && used+c > budgetChars {
			break
		}
		used += c
		keep[idx] = true
	}

	// 保留集合必须保持 tool_calls 与 tool 结果成对（双向闭包）：
	//   - 保留了某 assistant.tool_calls，就把它后续对应的 tool 结果一起保留；
	//   - 保留了某 tool 消息，就把它对应的 assistant.tool_calls 一起保留；
	//   - 请求里本来就没有对应 call 的 tool 消息才剔除（历史上已孤立的脏数据）。
	// 这样既不产生孤立 tool 消息，也不会把最新一条（通常是 tool 结果）删掉。
	keep = closeToolPairs(msgs, keep)

	// 组装输出（保持原顺序）并计算删除区间：同一角色连续被删合并为一个区间，
	// 角色变化或遇到保留消息就切段，保证 Start/End/Role 真实准确。
	out := make([]any, 0, len(msgs))
	var ranges []MessageRange
	delStart := -1
	delRole := ""
	flush := func(end int) {
		if delStart >= 0 && end > delStart {
			ranges = append(ranges, MessageRange{Start: delStart, End: end, Role: delRole})
		}
		delStart = -1
		delRole = ""
	}
	for i, m := range msgs {
		if keep[i] || msgRole(m) == "system" {
			flush(i)
			out = append(out, m)
			continue
		}
		role := msgRole(m)
		if delStart < 0 {
			delStart = i
			delRole = role
		} else if role != delRole {
			flush(i)
			delStart = i
			delRole = role
		}
	}
	flush(len(msgs))
	return out, ranges
}

// closeToolPairs 让保留集合对 tool_calls 与 tool 结果成对闭合（双向闭包）。
// 保留的调用补回其结果、保留的结果补回其调用；无对应 call 的脏 tool 消息从保留集合剔除。
func closeToolPairs(msgs []any, keep map[int]bool) map[int]bool {
	// 全量索引：tool_call_id → 消息下标；以及每条 assistant 消息拥有的 call id
	assistantByCallID := map[string]int{}
	assistantCallIDs := map[int][]string{}
	for i, m := range msgs {
		mm, ok := m.(map[string]any)
		if !ok {
			continue
		}
		tcs, _ := mm["tool_calls"].([]any)
		if len(tcs) == 0 {
			continue
		}
		for _, tc := range tcs {
			tcm, ok := tc.(map[string]any)
			if !ok {
				continue
			}
			id := strOf(tcm, "id")
			if id == "" {
				continue
			}
			assistantByCallID[id] = i
			assistantCallIDs[i] = append(assistantCallIDs[i], id)
		}
	}
	// 1) 保留的 tool 消息 → 其对应 assistant.tool_calls 保留
	for i, m := range msgs {
		if !keep[i] || msgRole(m) != "tool" {
			continue
		}
		mm, _ := m.(map[string]any)
		id := strOf(mm, "tool_call_id")
		if id == "" {
			continue
		}
		if ai, ok := assistantByCallID[id]; ok {
			keep[ai] = true
		}
	}
	// 2) 保留的 assistant.tool_calls → 其后续对应 tool 结果保留（迭代到不动点，
	//    因为补回的 assistant 可能又带出它自己的其它 tool 结果）
	for changed := true; changed; {
		changed = false
		for i := range msgs {
			if !keep[i] {
				continue
			}
			for _, id := range assistantCallIDs[i] {
				for j, m := range msgs {
					if j <= i || keep[j] || msgRole(m) != "tool" {
						continue
					}
					mm, _ := m.(map[string]any)
					if strOf(mm, "tool_call_id") == id {
						keep[j] = true
						changed = true
					}
				}
			}
		}
	}
	// 3) 保留集合里的孤儿 tool 消息（请求里根本没有对应 call）剔除
	for i, m := range msgs {
		if !keep[i] || msgRole(m) != "tool" {
			continue
		}
		mm, _ := m.(map[string]any)
		id := strOf(mm, "tool_call_id")
		if id == "" {
			continue
		}
		if _, ok := assistantByCallID[id]; !ok {
			delete(keep, i)
		}
	}
	return keep
}

// msgRole 取消息角色（非 map 返回空）
func msgRole(m any) string {
	mm, ok := m.(map[string]any)
	if !ok {
		return ""
	}
	return strOf(mm, "role")
}

// estimateBodyTokens 用唯一估算入口估算请求输入（messages + tools + system）
func estimateBodyTokens(body map[string]any, model string) int64 {
	if body == nil {
		return 0
	}
	msgs := ctxBodyMessages(body)
	est := EstimateTokens(EstimateInput{
		Model:    model,
		Messages: msgs,
		Tools:    body["tools"],
		System:   ctxBodySystem(body),
	})
	return est.Total
}

// ctxTrimBudgetChars 可用 token 预算折算成字符预算（保守）
//
// 按每 token 1.5 个字符折算：CJK 0.6 token/字 ≈ 1.67 字/token，留 10% 余量；
// 英文 0.25 token/字 = 4 字/token，1.5 更保守（裁多不裁少）。
// 没有可用 token 预算时返回 0（表示无法给出目标，不裁剪）。
func ctxTrimBudgetChars(available int) int {
	if available <= 0 {
		return 0
	}
	return int(float64(available) * 1.5)
}

// trimBodyToFit 授权裁剪：反复收口字符预算直到估算 token 不超过 available
//
// 单靠一次字符预算折算不能保证估算不超（文本构成不同：CJK/英文比例不同），
// 所以按「当前估算 × 可用/当前」比例迭代收口，最多 8 轮，避免无限循环。
// 返回 (新 body, TrimInfo)；没裁掉任何消息时 TrimInfo 为 nil。
func (a *App) trimBodyToFit(body map[string]any, model string, available int, reason string) (map[string]any, *TrimInfo) {
	msgs := ctxBodyMessages(body)
	if len(msgs) == 0 || available <= 0 {
		return body, nil
	}
	beforeToks := estimateBodyTokens(body, model)
	if beforeToks <= int64(available) {
		return body, nil
	}
	charBudget := ctxTrimBudgetChars(available)
	bestBody := body
	var bestInfo *TrimInfo
	for round := 0; round < 8; round++ {
		trimmed, ranges := trimMessagesForBudget(msgs, charBudget)
		if len(trimmed) >= len(msgs) {
			break
		}
		nb := copyMap(body)
		nb["messages"] = trimmed
		afterToks := estimateBodyTokens(nb, model)
		info := &TrimInfo{
			BeforeMessages: len(msgs),
			AfterMessages:  len(trimmed),
			BeforeTokens:   beforeToks,
			AfterTokens:    afterToks,
			RemovedRanges:  ranges,
			Reason:         reason,
			Authorized:     true,
		}
		bestBody, bestInfo = nb, info
		if afterToks <= int64(available) {
			break
		}
		// 仍超限：按比例继续收口（保留 90% 余量，避免贴着边界来回）
		next := int(float64(charBudget) * float64(available) / float64(afterToks) * 0.9)
		if next >= charBudget || next <= 0 {
			// 预算不能再降：保留最后一次结果（已裁掉可裁的）
			break
		}
		charBudget = next
	}
	if bestInfo == nil {
		return body, nil
	}
	return bestBody, bestInfo
}
