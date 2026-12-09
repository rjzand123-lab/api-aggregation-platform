// 成功后的绑定写入与受控迁移（2026-11-30 整改 · 第七部分）
//
// ## 写入时机
//
// 只在**上游真正成功**之后写（与旧 onKeySuccess 同一时机）。
// 失败路径不写：一次失败的尝试不该改变会话的稳定组合。
//
// ## 三种写入情形
//
//  1. 命中绑定且组合未变 → 推进水位并续 TTL（不动 generation）
//  2. 命中绑定但账号变了（账号级迁移）→ CAS 替换，generation +1
//  3. 无绑定（新会话）→ 仅在键不存在时创建
//
// ## 账号级迁移规则（产品要求 §3）
//
// 原账号失效/禁用/额度耗尽/积分用完时：
//   - **优先保持原渠道**，在原渠道内选其他可用账号
//   - 成功后更新绑定，并记录迁移原因
//   - 不得因为账号排序变化而迁移
//
// 实现方式：迁移决策由 ResolveBoundSource 给出 MigrateReason，
// 真正的「选哪个新账号」仍由账号层 prepareKeyCandidates 完成
// （它会洗牌并跳过不可用账号），成功后用实际成功的 keyID 写绑定。
// 这样账号层逻辑完全复用，不需要为迁移另写一套选号逻辑。
package app

import "log"

// CommitSessionRoute 请求成功后提交绑定
//
// prev 是选源阶段命中的绑定（新会话时为 nil），
// sourceID/keyID 是**本次实际成功**的渠道与账号。
func (a *App) CommitSessionRoute(clientKeyID int, fingerprint string, prev *SessionRoute,
	sourceID, keyID, msgCount int, model string) bool {

	if a.Redis == nil || clientKeyID <= 0 || fingerprint == "" || sourceID <= 0 || keyID <= 0 {
		return false
	}
	cur := &SessionRoute{SourceID: sourceID, KeyID: keyID}
	reason := MigrateReasonNone
	if prev.Valid() {
		reason = a.inferMigrateReason(prev, sourceID, keyID)
	}
	ok := a.SessionRouteTouch(clientKeyID, fingerprint, prev, cur, msgCount, model, reason, sessionBindTTL)
	if !ok && prev.Valid() {
		// 兜底：CAS 失败说明并发下绑定已被别人改走。
		// 不强行覆盖（那会破坏「旧请求不得覆盖新绑定」），
		// 只记日志，让下一个请求按新绑定走。
		log.Printf("会话绑定: 提交被拒（并发已变更）key=%d fp=%s want=(%d,%d) prev=(%d,%d,gen=%d)",
			clientKeyID, TruncRunes(fingerprint, 8), sourceID, keyID,
			prev.SourceID, prev.KeyID, prev.Generation)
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
		// 这里给通用标记，具体原因见选源阶段的 session_migrate_reason 诊断字段。
		return MigrateReasonSourceGone
	}
	// 同渠道换账号：区分额度/积分/其他
	if a.QuotaCooldownActive(prev.KeyID) {
		return MigrateReasonKeyQuota
	}
	return MigrateReasonKeyGone
}

// BindForCurrentRequest 本次请求应使用的绑定账号（供 failover 侧锁定）
//
// 返回 0 表示不锁定（无绑定或未启用粘性）。
//
// 用途：选源阶段已确定渠道，账号层需要知道「该用哪把密钥」。
// 与旧 SessionBindGet 的区别：旧的按源查询，新的用已解析的绑定，
// 不重复读 Redis（绑定已在选源时读到）。
func (a *App) BindForCurrentRequest(route *SessionRoute, msgCount int) int {
	if !route.Valid() {
		return 0
	}
	if ShouldTreatAsNewSession(route, msgCount) {
		return 0
	}
	return route.KeyID
}
