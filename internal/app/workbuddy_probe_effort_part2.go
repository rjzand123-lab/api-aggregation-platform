// 本文件由 workbuddy_probe_effort.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

// WorkBuddyProbeEffort 实测一个模型支持哪些思考档位
//
// 返回 map：validation / efforts / requests / reason（对齐 PHP 返回结构）。
func (a *App) WorkBuddyProbeEffort(cred *WorkBuddyCred, model string) map[string]any {
	requests := 0

	// 1) baseline：必须成功，否则无从判断
	requests++
	httpCode, body, err := a.workbuddyProbeSend(cred, model, nil)
	if !workbuddyProbeAccepted(httpCode, body) {
		return map[string]any{
			"validation": "unknown", "efforts": []string{}, "requests": requests,
			"reason": workbuddyProbeReason("baseline", httpCode, body, err),
		}
	}

	// 2) 哨兵：若被接受 → 上游不校验该字段 → 档位无意义
	requests++
	sentinel := workbuddyProbeSentinel()
	httpCode, body, err = a.workbuddyProbeSend(cred, model, &sentinel)
	if workbuddyProbeAccepted(httpCode, body) {
		return map[string]any{
			"validation": "non-validating", "efforts": []string{}, "requests": requests,
			"reason": "上游不校验 reasoning_effort，任何档位都会被接受，因此不提供档位选项",
		}
	}
	if !workbuddyProbeIsEffortRejection(httpCode, body) {
		return map[string]any{
			"validation": "unknown", "efforts": []string{}, "requests": requests,
			"reason": workbuddyProbeReason("sentinel", httpCode, body, err),
		}
	}

	// 3) 逐档扫描
	accepted := []string{}
	for _, effort := range workbuddyProbeEfforts {
		requests++
		httpCode, body, err = a.workbuddyProbeSend(cred, model, &effort)
		if workbuddyProbeAccepted(httpCode, body) {
			accepted = append(accepted, effort)
			continue
		}
		if workbuddyProbeIsEffortRejection(httpCode, body) {
			continue
		}
		// 出现无法归因的失败：整轮作废，不返回半份结论
		return map[string]any{
			"validation": "unknown", "efforts": []string{}, "requests": requests,
			"reason": workbuddyProbeReason("level "+effort, httpCode, body, err),
		}
	}
	return map[string]any{
		"validation": "validating", "efforts": accepted, "requests": requests, "reason": "",
	}
}

// min 辅助（Go 1.21+ 内置 min，这里显式定义避免依赖版本）
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
