// 会话绑定上下文的构建（会话粘性 / 密钥独占，第 14 条）。
//
// 从 failover_part2.go 按职责拆出（该文件已 238 行，逼近 240 死线）。
// 拆出理由：本文件只回答一个问题——「这次请求该用哪个会话身份」，
// 与故障转移的源遍历策略无关。
//
// ## 2026-12-01 修复：指纹必须由调用方传入，不得在此重算
//
// 改造前：选源阶段用**客户端原始 body** 算指纹（chat_select_bound_part2.go），
// 转发阶段用 **upBody（已裁剪）** 重算（本文件）。两者在发生上下文裁剪时
// 得到完全不同的指纹，后果是「刚写的绑定读不到 → 重新洗牌换账号 →
// 把新绑定写到另一个指纹键下」，即用户报的「切源再切回来会话数据错乱」。
//
// 现在：指纹与消息数在 httpsrv 层用原始 body 算一次，一路传到本文件，
// 选源与转发共用同一个值。本文件不再调用 SessionFingerprint。
package app

// buildBindCtx 构建会话绑定上下文
//
// fingerprint / msgCount 由调用方用**客户端原始请求**算出并传入：
//   - 选源阶段（SessionIdentityOf，由 httpsrv/chat_select.go 调用）
//   - 转发阶段复用同一个值，绝不用 upBody 重算
//
// 传空指纹表示无法识别会话（如空 messages 的探测请求）→ 不做绑定，
// 行为退回改造前（随机轮换）。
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

	// 读取全局会话绑定，供两处使用：
	//   ① 账号层：prepareKeyCandidates 用它锁定绑定账号
	//   ② 成功收尾：CommitSessionRoute 用它算 generation 与迁移原因
	//
	// 为什么在这里读而不是在选源阶段传下来：
	// 选源阶段在 httpsrv 层，bindCtx 在 app 层，跨层传参会让
	// failover 的签名再长一截。而这里读与选源阶段读的是同一个键，
	// 值一致；代价是一次 Redis GET（与旧实现读取次数相同，未增加）。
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

// sessionIdentity 本次请求的会话身份（指纹 + 消息数）
//
// 由 httpsrv 层用**客户端原始请求**算出，选源与转发共用同一份。
//
// 为什么必须显式传递而不是在 app 层重算：请求链路上有两个函数会删用户
// 历史（contexttrim_calc.go 的 ctxTrimToBudget、trae_part4.go 的
// TraeBuildRequest）。一旦发生裁剪，upBody 的 messages 与原始请求不再
// 相同，而内容指纹取的是「system + 首条 user」——被裁掉就变成另一个值。
// 转发阶段若用 upBody 重算，就会读不到选源阶段刚写的绑定，
// 于是重新洗牌换账号、并把新绑定写到另一个指纹键下（账号漂移 + 绑定分裂）。
type sessionIdentity struct {
	// Fingerprint 会话指纹（空 = 无法识别会话，不做绑定）
	Fingerprint string
	// MsgCount 客户端原始请求的 messages 条数（不是裁剪后的条数）
	MsgCount int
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
	return SessionIdentity{
		Fingerprint: SessionFingerprint(headers, body),
		MsgCount:    MessageCountOf(body),
	}
}

// sessionLockedState 该会话是否已锁定某个账号，以及锁定的账号 id
//
// ## 2026-12-01 修复：与 prepareKeyCandidates 用**同一个**绑定来源
//
// 改造前这里读 SessionBindGet（按源隔离的旧键 sess:{key}:{src}:{fp}），
// 而 prepareKeyCandidates 优先读 bctx.BoundRoute（全局键 session_route:*）。
// 两者可能给出相反结论：
//
//	候选被锁定成单账号 → 主源失败 → sessionLocked=false → 仍然切备源 → 换账号
//
// 这与「锁定后不换账号」的产品规则自相矛盾，也会让「切源再切回来」时
// 绑定关系被写乱。现在两边都从 bctx.BoundRoute 读（它已含旧键兼容，
// 见 sessionroute_legacy.go 的 SessionRouteGet）。
//
// ## 解绑口径必须与 prepareKeyCandidates 完全一致
//
// 额度耗尽（qcd）/ 积分用完（credit）都是「当天不可能恢复」的长冷却，
// 继续锁定只会让本会话每次请求都拿到同一个终态错误。两处必须同时解绑，
// 否则会出现「候选里解绑了、切源判断里还当锁定」的自相矛盾
// （见 failover_keys.go 的 keyCreditExhausted 注释）。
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
	if ShouldTreatAsNewSession(bctx.BoundRoute, bctx.MsgCount) {
		return false, 0
	}
	boundID := bctx.BoundRoute.KeyID
	// 绑定的账号已不在候选里（被停用/删除）→ 不算锁定
	if findKeyByID(keys, boundID) == nil {
		return false, 0
	}
	// 长冷却：当天不可能恢复，解绑改选同源其它账号。
	// 积分恢复（签到成功）后立即解除冷却。
	if sk := findKeyByID(keys, boundID); sk != nil {
		if active, _ := a.quotaCooldownForAccount(src, sk); active {
			return false, 0
		}
	}
	if a.keyCreditExhausted(src, keys, boundID) {
		return false, 0
	}
	return true, boundID
}
