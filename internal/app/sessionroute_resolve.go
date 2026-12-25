// 会话绑定优先的渠道解析：先读全局绑定并校验可用性，命中则直接返回绑定渠道不看排序，
// 不可用返回迁移原因、无绑定返回空原因交普通调度；本文件只做判定，迁移由其它文件协作。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"strings"
	"time"
)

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

	// ① 统一判定：消息数回退 / 绑定过期 → 新会话，不继承绑定
	host := a.ResolveSessionBindingHost(route, msgCount)
	if host.NewSession {
		a.invalidateBindingFor(route, host.Reason)
		if host.Reason == MigrateReasonExpired {
			a.clearSessionRoute(clientKeyID, fingerprint)
			return BoundSourceDecision{Route: route, MigrateReason: MigrateReasonExpired}
		}
		return BoundSourceDecision{}
	}

	// ② 渠道级校验：存在 / 启用 / 熔断 / 支持本次模型 / 不冷却 / 不限流 / 权限允许
	src := a.SourceByID(route.SourceID)
	if src == nil {
		return a.boundSourceRejected(route, MigrateReasonSourceGone)
	}
	if intOf(src, "status") != 1 {
		return a.boundSourceRejected(route, MigrateReasonSourceGone)
	}
	if !a.CircuitAllow("channel", route.SourceID) {
		return a.boundSourceRejected(route, MigrateReasonCircuitOpen)
	}
	if !a.sourceSupportsModel(src, clientModel) {
		return a.boundSourceRejected(route, MigrateReasonModelUnsupported)
	}
	if a.SourceCooldownActive(route.SourceID) {
		return a.boundSourceRejected(route, MigrateReasonSourceGone)
	}
	if a.SourceRateLimited(route.SourceID, clientModel) {
		return a.boundSourceRejected(route, MigrateReasonSourceGone)
	}
	if !a.SourceRouteAllowedRelay(ctx.KeyType, src, ctx.UserID, ctx.TierMask, ctx.RelayAllowed) {
		return a.boundSourceRejected(route, MigrateReasonSourceGone)
	}
	if ctx.TierHint != nil && intOf(src, "tier") != *ctx.TierHint {
		return a.boundSourceRejected(route, MigrateReasonModelUnsupported)
	}

	// ③ 账号级校验：绑定的账号必须仍在该渠道的启用账号里
	keys := a.SourceKeysEnabled(route.SourceID)
	if reason := a.boundAccountRejectReason(src, keys, route.KeyID); reason != "" {
		return a.boundSourceRejected(route, reason)
	}

	// ④ 全部通过：绑定可用，直接返回，**不看排序**
	return BoundSourceDecision{
		Source:     src,
		Route:      route,
		FromLegacy: res.FromLegacy,
		BoundKeyID: route.KeyID,
	}
}

// boundAccountRejectReason 账号级校验的迁移原因（空 = 账号可用）。
// 抽成独立函数便于测试用构造行覆盖禁用/过期/额度/积分分支，也保证与
// sessionLockedState 的「解绑口径」一致。
func (a *App) boundAccountRejectReason(src map[string]any, keys []map[string]any, keyID int) string {
	bound := findKeyByID(keys, keyID)
	if bound == nil {
		// 账号仍在但被停用 → disabled；彻底不存在 → key_gone
		if all := a.SourceKeysAll(intOf(src, "id")); findKeyByID(all, keyID) != nil {
			return MigrateReasonAccountDisabled
		}
		return MigrateReasonKeyGone
	}
	if !a.CircuitAllow("account", keyID) {
		return MigrateReasonCircuitOpen
	}
	if accountExpired(bound, a.Now()) {
		return MigrateReasonAccountExpired
	}
	// 额度耗尽 / 积分用完：当天不可能恢复，迁移到同渠道其他账号。
	// 用 quotaCooldownForAccount：积分恢复（签到成功）后立即解除冷却。
	if active, _ := a.quotaCooldownForAccount(src, bound); active {
		return MigrateReasonQuotaExhausted
	}
	if a.keyCreditExhausted(src, keys, keyID) {
		return MigrateReasonCreditExhausted
	}
	return ""
}

// boundSourceRejected 构造迁移结果并标记审计失效（Redis 绑定不清，等下次成功提交覆盖）
func (a *App) boundSourceRejected(route *SessionRoute, reason string) BoundSourceDecision {
	a.invalidateBindingFor(route, reason)
	return BoundSourceDecision{Route: route, MigrateReason: reason}
}

// accountExpired 账号有效期是否已过（expires_at 为空/无法解析视为不过期）
func accountExpired(row map[string]any, now time.Time) bool {
	lim := AccountLimitsFromRow(row)
	if lim.ExpiresAt == nil {
		return false
	}
	t, ok := parseExpiresAtTime(strings.TrimSpace(*lim.ExpiresAt))
	if !ok {
		return false
	}
	return !t.After(now)
}

// invalidateBindingFor 会话绑定失效审计（session_id 来自绑定自身，缺省用 fingerprint）
func (a *App) invalidateBindingFor(route *SessionRoute, reason string) {
	if a == nil || route == nil || reason == "" {
		return
	}
	sid := strings.TrimSpace(route.SessionID)
	if sid == "" {
		return
	}
	a.InvalidateSessionBinding(sid, reason)
}

// clearSessionRoute 绑定过期时清空 Redis 绑定（只删键，不影响并发中的其它请求）
func (a *App) clearSessionRoute(clientKeyID int, fingerprint string) {
	if a == nil || a.Redis == nil || clientKeyID <= 0 || fingerprint == "" {
		return
	}
	_, _ = a.Redis.Del(SessionRouteKey(clientKeyID, fingerprint))
}
