// 上下文：只留付费档位闸门；按估算提前裁剪已整体移除（2026-12-15）。
//
// 现在请求原样发上游，真撞「上下文超限」时由 failover 当场裁一次并重试
// （见 ctxtrim_retry.go），裁剪规模由实测学习决定。
package app

// CtxApplyResult 上下文处理结果（保留结构，供日志与诊断继续读取）
type CtxApplyResult struct {
	Body         map[string]any
	TrimApplied  bool
	TrimmedCount int
	Warned       bool
	Note         string
	// Reject 非空表示应拒绝该请求
	Reject string
}

// CtxApply 上下文处理入口：不再估算、不再裁剪、不再按窗口拒绝。
//
// 保留此函数是为了不改变调用方签名（重试路径、探测路径都在用）；
// 判定依据已改为「上游当场报超限」（见 CtxOverflowDetected）。
func (a *App) CtxApply(body map[string]any, src map[string]any, model string, key map[string]any) CtxApplyResult {
	return CtxApplyResult{Body: body}
}

// CtxApplyWithBudget 同 CtxApply（保留签名，供测试与离线校验）
func (a *App) CtxApplyWithBudget(body map[string]any, src map[string]any, model string, budget CtxBudget) CtxApplyResult {
	return CtxApplyResult{Body: body}
}