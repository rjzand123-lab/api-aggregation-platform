// 成功后的绑定写入与受控迁移（2026-11-30 整改 · 第七部分）
//
// ## 写入时机
//
// 详细决策记录已移入知识库与提交说明。
package app

import "log"

// CommitSessionRoute 请求成功后提交绑定
//
// prev 是选源阶段命中的绑定（新会话时为 nil），
// sourceID/keyID 是**本次实际成功**的渠道与账号。
func (a *App) CommitSessionRoute(clientKeyID int, fingerprint string, prev *SessionRoute,
	sourceID, keyID, msgCount int, model string) bool {
	return a.CommitSessionRouteWithSession(clientKeyID, fingerprint, prev, sourceID, keyID, msgCount, model, "", "")
}

// CommitSessionRouteWithSession 请求成功后提交绑定，并把本次归一化会话 ID（显式或平台生成）写入绑定与审计。
func (a *App) CommitSessionRouteWithSession(clientKeyID int, fingerprint string, prev *SessionRoute,
	sourceID, keyID, msgCount int, model, sessionID, sessionSource string) bool {

	if a.Redis == nil || clientKeyID <= 0 || fingerprint == "" || sourceID <= 0 || keyID <= 0 {
		return false
	}
	cur := &SessionRoute{SourceID: sourceID, KeyID: keyID}
	reason := MigrateReasonNone
	if prev.Valid() {
		reason = a.inferMigrateReason(prev, sourceID, keyID)
	}
	meta := a.sessionRouteMetaOf(clientKeyID, fingerprint, prev, sourceID, keyID, model, sessionBindTTL, sessionID, sessionSource)
	applySessionRouteMeta(cur, meta)
	ok := a.SessionRouteTouch(clientKeyID, fingerprint, prev, cur, msgCount, model, reason, sessionBindTTL)
	if !ok && prev.Valid() {
		// 兜底：CAS 失败说明并发下绑定已被别人改走。
		// 不强行覆盖（那会破坏「旧请求不得覆盖新绑定」），
		// 只记日志，让下一个请求按新绑定走。
		log.Printf("会话绑定: 提交被拒（并发已变更）key=%d fp=%s want=(%d,%d) prev=(%d,%d,gen=%d)",
			clientKeyID, TruncRunes(fingerprint, 8), sourceID, keyID,
			prev.SourceID, prev.KeyID, prev.Generation)
		return false
	}
	if ok {
		gen := int64(1)
		if prev.Valid() {
			gen = prev.Generation
			if prev.SourceID != sourceID || prev.KeyID != keyID {
				gen = prev.Generation + 1
			}
		}
		next := &SessionRoute{
			Generation: gen, SourceID: sourceID, KeyID: keyID,
			SessionID: meta.SessionID, Source: meta.Source, ProviderID: meta.ProviderID,
			AccountKey: meta.AccountKey, UpstreamModel: meta.UpstreamModel,
			PublicModel: meta.PublicModel, CapabilitySnapshotID: meta.CapabilitySnapshotID,
			ExpiresAt: meta.ExpiresAt, MigrationReason: reason,
		}
		a.upsertBindingAudit(clientKeyID, 0, prev, next, reason)
	}
	return ok
}

// inferMigrateReason 推断迁移原因（用于审计）
//
// 只在「原绑定存在但组合变化」时调用。
// 账号变了但渠道没变 → 账号级迁移；渠道变了 → 渠道级迁移。
func (a *App) inferMigrateReason(prev *SessionRoute, sourceID, keyID int) string {
	if !prev.Valid() {
		return MigrateReasonNone
	}
	if prev.SourceID == sourceID && prev.KeyID == keyID {
		return MigrateReasonNone
	}
	if prev.SourceID != sourceID {
		// 渠道变了：原因由上一阶段判定（源不支持模型/源不可用）最准确，
		// 这里补熔断与通用标记，具体原因见选源阶段的 session_migrate_reason 诊断字段。
		if a.CircuitStateOf("channel", prev.SourceID) == cbStateOpen {
			return MigrateReasonCircuitOpen
		}
		return MigrateReasonSourceGone
	}
	// 同渠道换账号：区分额度/积分/其他
	if !a.CircuitAllow("account", prev.KeyID) {
		return MigrateReasonCircuitOpen
	}
	if prevKey := findKeyByID(a.SourceKeysAll(prev.SourceID), prev.KeyID); prevKey != nil {
		if accountExpired(prevKey, a.Now()) {
			return MigrateReasonAccountExpired
		}
		if intOf(prevKey, "enabled") != 1 {
			return MigrateReasonAccountDisabled
		}
	}
	if a.QuotaCooldownActive(prev.KeyID) {
		return MigrateReasonQuotaExhausted
	}
	return MigrateReasonKeyGone
}

// BindForCurrentRequest 本次请求应使用的绑定账号（供 failover 侧锁定）
//
// 返回 0 表示不锁定（无绑定或未启用粘性）。
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) BindForCurrentRequest(route *SessionRoute, msgCount int) int {
	if !route.Valid() {
		return 0
	}
	if !a.ResolveSessionBindingHost(route, msgCount).Usable() {
		return 0
	}
	return route.KeyID
}
