// 会话绑定优先的渠道解析（2026-11-30 整改 · 第四部分）
//
// ## 本次改造的调度顺序变化
//
// 改造前（chatSelectSource → SourceCandidates 排序 → cands[0]）：
// 渠道排序**先**决定目标渠道，渠道内账号粘性只在选中源之后生效。
// 于是「改渠道 priority / 加新渠道」会让已绑定会话迁移渠道。
//
// 改造后（本文件 ResolveBoundSource）：
//
//	① 读全局绑定（新键优先，旧键兜底）
//	② 有绑定 → 验证该绑定是否仍可用（渠道存在且启用、支持本次模型、
//	   不在冷却、不限流、账号仍存在且可用）
//	③ 可用 → 直接返回绑定渠道，**完全不看排序**
//	④ 不可用 → 返回 nil + 迁移原因，交调用方走受控迁移
//	⑤ 无绑定 → 返回 nil + 空原因，交调用方走普通调度
//
// 这样「普通渠道排序不得在读取会话绑定之前决定已有会话的目标渠道」
// 就从结构上得到保证：排序函数在绑定命中时根本不会被调用。
//
// ## 为什么不在这里做迁移
//
// 迁移需要「选新渠道 + 选新账号 + 更新绑定」三步，涉及调度层与账号层，
// 放在这里会让本文件同时依赖两边。本文件只做**判定**，
// 迁移由 sessionroute_migrate.go 与 failover 侧协作完成。
package app

// BoundSourceDecision 绑定解析结果
type BoundSourceDecision struct {
	// Source 可用的绑定渠道（nil = 无可用绑定，需调度或迁移）
	Source map[string]any
	// Route 命中的绑定（nil = 未命中）
	Route *SessionRoute
	// FromLegacy 绑定来自旧键迁移
	FromLegacy bool
	// LegacyConflict 旧键跨渠道冲突，无法自动决策
	LegacyConflict bool
	// MigrateReason 绑定不可用的原因（空 = 无绑定，非迁移场景）
	MigrateReason string
	// BoundKeyID 绑定的账号 id（>0 表示应优先用它）
	BoundKeyID int
}

// ResolveBoundSource 尝试用会话绑定解析出目标渠道
//
// ctx 提供本次请求的准入条件（档位、权限、是否要 vision 等）。
// msgCount 是本次请求的 messages 条数，用于「新会话」判定。
func (a *App) ResolveBoundSource(clientKeyID int, fingerprint, clientModel string,
	msgCount int, ctx SelectCtx) BoundSourceDecision {

	res := a.SessionRouteGet(clientKeyID, fingerprint)
	if res.LegacyConflict {
		// 跨渠道旧绑定冲突：不猜。按新会话调度，冲突已在 SessionRouteGet 里记日志。
		return BoundSourceDecision{LegacyConflict: true}
	}
	if !res.Route.Valid() {
		return BoundSourceDecision{}
	}
	route := res.Route

	// ① 消息数明显回退 → 新会话，不继承绑定
	if ShouldTreatAsNewSession(route, msgCount) {
		return BoundSourceDecision{}
	}

	// ② 渠道级校验：存在 / 启用 / 支持本次模型 / 不冷却 / 不限流 / 权限允许
	src := a.SourceByID(route.SourceID)
	if src == nil {
		return BoundSourceDecision{Route: route, MigrateReason: MigrateReasonSourceGone}
	}
	if intOf(src, "status") != 1 {
		return BoundSourceDecision{Route: route, MigrateReason: MigrateReasonSourceGone}
	}
	if !SourceSupports(src, clientModel) {
		return BoundSourceDecision{Route: route, MigrateReason: MigrateReasonSourceNoModel}
	}
	if a.SourceCooldownActive(route.SourceID) {
		return BoundSourceDecision{Route: route, MigrateReason: MigrateReasonSourceGone}
	}
	if a.SourceRateLimited(route.SourceID, clientModel) {
		return BoundSourceDecision{Route: route, MigrateReason: MigrateReasonSourceGone}
	}
	if !a.SourceRouteAllowedRelay(ctx.KeyType, src, ctx.UserID, ctx.TierMask, ctx.RelayAllowed) {
		return BoundSourceDecision{Route: route, MigrateReason: MigrateReasonSourceGone}
	}
	if ctx.TierHint != nil && intOf(src, "tier") != *ctx.TierHint {
		return BoundSourceDecision{Route: route, MigrateReason: MigrateReasonSourceNoModel}
	}

	// ③ 账号级校验：绑定的账号必须仍在该渠道的启用账号里
	keys := a.SourceKeysEnabled(route.SourceID)
	bound := findKeyByID(keys, route.KeyID)
	if bound == nil {
		return BoundSourceDecision{Route: route, MigrateReason: MigrateReasonKeyGone}
	}
	// 额度耗尽 / 积分用完：当天不可能恢复，迁移到同渠道其他账号。
	// 用 quotaCooldownForAccount：积分恢复（签到成功）后立即解除冷却。
	if active, _ := a.quotaCooldownForAccount(src, bound); active {
		return BoundSourceDecision{Route: route, MigrateReason: MigrateReasonKeyQuota}
	}
	if a.keyCreditExhausted(src, keys, route.KeyID) {
		return BoundSourceDecision{Route: route, MigrateReason: MigrateReasonKeyCredit}
	}

	// ④ 全部通过：绑定可用，直接返回，**不看排序**
	return BoundSourceDecision{
		Source:     src,
		Route:      route,
		FromLegacy: res.FromLegacy,
		BoundKeyID: route.KeyID,
	}
}

// BoundSourceStillValid 迁移后校验「原渠道是否仍可用」（仅渠道维度）
//
// 用途：账号级迁移（原账号坏、渠道好）需要判断该留在原渠道还是换渠道。
func (a *App) BoundSourceStillValid(route *SessionRoute, clientModel string, ctx SelectCtx) bool {
	if !route.Valid() {
		return false
	}
	src := a.SourceByID(route.SourceID)
	if src == nil || intOf(src, "status") != 1 {
		return false
	}
	if !SourceSupports(src, clientModel) {
		return false
	}
	if a.SourceCooldownActive(route.SourceID) || a.SourceRateLimited(route.SourceID, clientModel) {
		return false
	}
	if !a.SourceRouteAllowedRelay(ctx.KeyType, src, ctx.UserID, ctx.TierMask, ctx.RelayAllowed) {
		return false
	}
	if ctx.TierHint != nil && intOf(src, "tier") != *ctx.TierHint {
		return false
	}
	return true
}
