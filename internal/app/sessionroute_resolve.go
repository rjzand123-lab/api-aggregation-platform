// 会话绑定优先的渠道解析：先读全局绑定并校验可用性，命中则直接返回绑定渠道不看排序，
// 不可用返回迁移原因、无绑定返回空原因交普通调度；本文件只做判定，迁移由其它文件协作。
// 详细决策记录已移入知识库与提交说明。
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
	if !a.sourceSupportsModel(src, clientModel) {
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
