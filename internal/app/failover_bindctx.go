// 会话绑定上下文的构建（会话粘性 / 密钥独占）。
// 指纹与消息数由调用方用客户端原始请求算一次并传入（选源与转发共用），本文件不重算。
// 绑定来源统一读 bctx.BoundRoute（全局键 session_route，兼容旧键）。
package app

// buildBindCtx 构建绑定上下文；fingerprint/msgCount 由调用方用客户端原始请求算出传入。
// 空指纹 → 不绑定（随机轮换）。
func (a *App) buildBindCtx(src map[string]any, client *Client,
	fingerprint string, msgCount int, clientModel string) bindCtx {

	affinity := a.SessionAffinityEnabled(src)
	exclusive := a.KeyExclusiveEnabled(src)

	// UserID 必须**无条件**带上（2026-11-27）：
	// 贡献者优先排序不依赖会话粘性/密钥独占，它由「该用户是否贡献了
	// 本源的密钥」决定。若跟着下面那个「两个功能都关就提前返回」的
	// 分支一起丢，绝大多数渠道（默认两个开关都是关）的贡献者
	// 永远优先不到自己的账号，权益形同虚设。
	uid := 0
	if client != nil && client.UserID != nil {
		uid = *client.UserID
	}

	if !affinity && !exclusive {
		return bindCtx{UserID: uid}
	}

	// 读取全局会话绑定：账号层锁定与成功后提交（generation/迁移原因）共用。
	// 与选源阶段读同一个键，代价一次 Redis GET。
	var bound *SessionRoute
	if affinity && fingerprint != "" {
		if res := a.SessionRouteGet(client.KeyID, fingerprint); res.Route.Valid() {
			bound = res.Route
		}
	}

	return bindCtx{
		ClientKeyID: client.KeyID,
		SourceID:    intOf(src, "id"),
		Fingerprint: fingerprint,
		MsgCount:    msgCount,
		Affinity:    affinity,
		Exclusive:   exclusive,
		UserID:      uid,
		BoundRoute:  bound,
		ClientModel: clientModel,
	}
}

// sessionIdentity 本次请求的会话身份（指纹 + 消息数）；由 httpsrv 层用客户端原始请求算一次。
// 不能在转发层用裁剪后的 upBody 重算，否则指纹漂移、绑定读不到又写分裂。
type sessionIdentity struct {
	// Fingerprint 会话指纹（空 = 无法识别会话，不做绑定）
	Fingerprint string
	// MsgCount 客户端原始请求的 messages 条数（不是裁剪后的条数）
	MsgCount int
	// SessionID 归一化会话 ID（显式来源时非空；降级由绑定提交侧按 (clientKeyID, fingerprint) 生成）
	SessionID string
	// SessionIDSource 会话 ID 来源（见 SessionSource* 常量；空 = 无可识别来源）
	SessionIDSource string
}

// SessionIdentity 是 sessionIdentity 的导出别名
//
// httpsrv 层需要用**客户端原始请求**算出会话身份并传给转发层，
// 但结构体本身只在 app 包内使用。用别名而不是复制一份：
// 两处字段语义必须完全一致，复制会漂移。
type SessionIdentity = sessionIdentity

// SessionIdentityOf 从请求头与原始 body 推导会话身份
//
// 这是**唯一**应该被 httpsrv 层调用的入口：选源与转发共用它的结果，
// 保证两阶段看到同一个指纹（2026-12-01 修复「切源再切回来绑定分裂」）。
func SessionIdentityOf(headers map[string]string, body map[string]any) SessionIdentity {
	fp := SessionFingerprint(headers, body)
	// clientKeyID 传 0：这里只取显式标识，降级绑定由绑定提交侧按 (clientKeyID, fingerprint) 生成。
	id, src := NormalizeSessionID("", headers, body, 0, fp)
	return SessionIdentity{
		Fingerprint:     fp,
		MsgCount:        MessageCountOf(body),
		SessionID:       id,
		SessionIDSource: src,
	}
}

// sessionLockedState 该会话是否锁定在某个账号（严格粘性）。
// 与 prepareKeyCandidates 同源（bctx.BoundRoute）、同解绑口径（额度/积分耗尽即解绑）。
// 共享号与普通号同等参与锁定（2026-12-19）。
func (a *App) sessionLockedState(src map[string]any, bctx bindCtx, keys []map[string]any) (bool, int) {
	if !bctx.Affinity || bctx.Fingerprint == "" {
		return false, 0
	}
	// 只认「属于当前源」的绑定：source_keys.id 是全局主键，
	// 拿别的源的账号 id 在本源候选里找必然找不到（见 bindCtx.SourceID 注释）。
	if !bctx.BoundRoute.Valid() || bctx.BoundRoute.SourceID != bctx.SourceID {
		return false, 0
	}
	// 消息数明显回退 = 用户开了新对话，不继承绑定（与选源阶段同口径）
	if !a.ResolveSessionBindingHost(bctx.BoundRoute, bctx.MsgCount).Usable() {
		return false, 0
	}
	boundID := bctx.BoundRoute.KeyID
	sk := findKeyByID(keys, boundID)
	if sk == nil {
		return false, 0 // 绑定的账号已不在候选里（被停用/删除）
	}

	// 长冷却：当天不可能恢复，解绑改选同源其它账号。
	// 积分恢复（签到成功）后立即解除冷却。
	if active, _ := a.quotaCooldownForAccount(src, sk); active {
		return false, 0
	}
	if a.keyCreditExhausted(src, keys, boundID) {
		return false, 0
	}
	return true, boundID
}
