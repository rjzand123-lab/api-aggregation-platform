// 调度会话固定策略(30)：有效绑定命中时只保留绑定账号；绑定不可用则允许迁移。
package app

// applySessionStrategy order 30：有有效会话绑定且绑定候选仍存活时只保留它。
//
// 手动指定优先（手动目标与历史绑定冲突时听手动）；新会话判定与账号层
// boundKeyForRequest/sessionLockedState 共用 ShouldTreatAsNewSession 同一函数。
func applySessionStrategy(ctx *DispatchContext, cands []DispatchCandidate) []DispatchCandidate {
	if ctx == nil || ctx.Req.Manual != nil {
		return cands
	}
	bound := ctx.BoundRoute
	if !bound.Valid() {
		return cands
	}
	if ShouldTreatAsNewSession(bound, ctx.Req.MsgCount) {
		return cands
	}
	if !ctx.sessionAffinityAllowed(bound.SourceID) {
		return cands
	}
	hit := -1
	for i := range cands {
		if cands[i].ChannelID == bound.SourceID && cands[i].AccountID == bound.KeyID {
			hit = i
			break
		}
	}
	if hit < 0 {
		// 绑定目标已不在候选（停用/冷却/熔断/排除）：允许迁移到其余候选。
		return cands
	}
	return []DispatchCandidate{cands[hit]}
}

// sessionAffinityAllowed 该渠道是否启用会话粘性（无源行/无 App 时按绑定存在即启用）。
func (ctx *DispatchContext) sessionAffinityAllowed(channelID int) bool {
	if ctx.App == nil {
		return true
	}
	var src map[string]any
	for _, s := range ctx.Sources {
		if intOf(s, "id") == channelID {
			src = s
			break
		}
	}
	if src == nil {
		return true
	}
	return ctx.App.SessionAffinityEnabled(src)
}
