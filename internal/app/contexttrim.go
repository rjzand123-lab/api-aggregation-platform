// 上下文处理入口（阶段 5.4）：computeContextBudget → 窗口未知放行 → 估算与 Available 比较 →
// 未超限放行；超限未授权返回含 context/limit/estimated 的拒绝；授权则裁剪并写 TrimInfo。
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
	// TrimInfo 本次裁剪的可追踪信息（仅发生裁剪时非 nil）
	TrimInfo *TrimInfo
	// Budget 本次上下文预算分解（诊断/日志用）
	Budget *ContextBudget
	// Estimated 估算的输入 token（messages+tools+system）
	Estimated int
}

// CtxApply 上下文处理入口
//
// key 是客户端密钥行（client_keys 全字段）：密钥级 trim_accept 优先于全局
// settings.context_trim_accept，口径统一走 CtxTrimAuthorized。
func (a *App) CtxApply(body map[string]any, src map[string]any, model string, key map[string]any) CtxApplyResult {
	if body == nil {
		return CtxApplyResult{}
	}
	mode := a.CtxModeResolve(src, model)
	b := a.computeContextBudget(src, model, body, mode)

	// 窗口未知：Window<=0 且读不到 InputLimit（Available=0）→ 放行，
	// 不知道上限就无从判断，拒绝等于把所有未配置窗口的渠道一刀切掉。
	if b.Window <= 0 && b.InputLimit <= 0 {
		return CtxApplyResult{Body: body, Budget: &b}
	}

	est := int(estimateBodyTokens(body, model))
	res := CtxApplyResult{Body: body, Budget: &b, Estimated: est}
	if est <= b.Available {
		return res
	}

	// 超限：看统一授权
	if !a.CtxTrimAuthorized(key) {
		res.Reject = a.ctxOverflowRejectBudget(int64(est), b)
		return res
	}

	// 授权裁剪
	nb, info := a.trimBodyToFit(body, model, b.Available, "overflow")
	if info == nil {
		// 裁不掉任何东西（system 已占满/仅剩一条）：仍按超限拒绝，不静默放行
		res.Reject = a.ctxOverflowRejectBudget(int64(est), b)
		return res
	}
	b.Strategy = "trim"
	b.Chosen = b.Available
	b.TrimInfo = info
	res.Body = nb
	res.TrimApplied = true
	res.TrimmedCount = info.BeforeMessages - info.AfterMessages
	res.TrimInfo = info
	res.Budget = &b
	res.Estimated = int(info.AfterTokens)
	return res
}

// CtxApplyWithBudget 同 CtxApply（保留签名，供测试与离线校验）
//
// 传入的 budget 是旧 CtxBudget 结构（CtxBudgetFor 的产物）；本函数按它携带的
// 窗口/预留推导新预算分解，不改变旧签名与旧字段语义。
func (a *App) CtxApplyWithBudget(body map[string]any, src map[string]any, model string, budget CtxBudget) CtxApplyResult {
	if body == nil {
		return CtxApplyResult{}
	}
	// 旧预算里窗口未知（Tokens 与 Window 都为 nil）→ 沿用旧口径放行
	if budget.Tokens == nil && budget.Window == nil {
		return CtxApplyResult{Body: body}
	}
	// 无密钥上下文时授权跟随全局 settings.context_trim_accept
	return a.CtxApply(body, src, model, nil)
}
