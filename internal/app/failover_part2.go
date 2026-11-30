// 本文件由 failover.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"context"
	"log"
	"time"
)

// ProxyWithFailover 带故障切换的转发
//
// allowModelSwitch 仅 auto 模式为 true：显式指定模型时绝不偷换模型。
func (a *App) ProxyWithFailover(
	ctx context.Context,
	src map[string]any,
	body map[string]any,
	stream bool,
	clientModel string,
	client *Client,
	tierHint *int,
	allowModelSwitch bool,
	session map[string]string,
) *FailoverResult {
	recvAt := time.Now()
	keys := a.SourceKeysEnabled(intOf(src, "id"))

	bctx := a.buildBindCtx(src, body, client, session)
	retryDeadline := a.retryDeadlineFor(src, clientModel, client)

	var lastFail *AttemptResult

	// 会话是否已锁定某把密钥（严格粘性生效的前提）。
	//
	// 在主源尝试**之前**先读一次，用途是决定「主源失败后要不要切备源」：
	// 已锁定 = 该会话已有稳定账号，切备源会换账号（风控特征）→ 不切。
	// 未锁定 = 首次请求，还没有账号可漂移 → 正常切源是纯收益。
	//
	// 这里多读一次 Redis 是有意的：trySource 内部还会再读一次（它要拿到
	// 具体的 boundKeyID 去锁定候选）。这次读只为一个布尔判断，开销是
	// 一次 GET，相比「切错账号被上游风控」的代价可以忽略。
	//
	// 绑定账号「今日额度耗尽」不算锁定（2026-11-25 修复无限重试）：
	// 那是到次日刷新的长冷却，当天不可能恢复。若仍按锁定处理，主源必然
	// 失败、又不许切备源，客户端每次重试都拿到同一个 429 —— 一次都成功
	// 不了。额度耗尽时换账号的代价（风控特征）远小于「完全不可用」。
	sessionLocked := false
	if bctx.Affinity && bctx.Fingerprint != "" {
		boundID := a.SessionBindGet(
			bctx.ClientKeyID, bctx.SourceID, bctx.Fingerprint, bctx.MsgCount)
		// 绑定的 key 若「额度耗尽」或「积分用完」，都已不可能在本源恢复，
		// 此时不算锁定 → 允许正常切备源（与 prepareKeyCandidates 的解绑口径一致）。
		sessionLocked = boundID > 0 &&
			!a.QuotaCooldownActive(boundID) &&
			!a.keyCreditExhausted(src, keys, boundID)
	}

	// ① 优先源 + ② 多备源遍历
	if r := a.fallbackChain(ctx, src, body, stream, clientModel, client, tierHint,
		keys, allowModelSwitch, retryDeadline, bctx, sessionLocked, &lastFail); r != nil {
		r.RecvAt = recvAt
		return r
	}

	// 全部失败
	return buildAllFailedResult(src, lastFail, recvAt, client, clientModel)
}

// buildAllFailedResult 组装「全部源都失败」的最终结果
//
// 失败也要带上是哪把 key、哪个源挂的：之前恒为 nil，日志里
// source_key_id / source_key_note 全空，无法定位故障密钥。
//
// Source 用「最后真正失败的那个源」而不是初始 src：failover 可能已切到备源，
// 用初始 src 会把失败记到无辜的源头上（并让它被冷却），真正坏的源却 fail_count=0。
// 注意 Model 仍用 clientModel —— 那是客户端请求的名字，与源无关。
func buildAllFailedResult(src map[string]any, lastFail *AttemptResult, recvAt time.Time,
	client *Client, clientModel string) *FailoverResult {

	final := lastFail
	if final == nil {
		final = &AttemptResult{Error: "上游请求失败（无可用密钥）"}
	}
	finalSource := src
	if final.LastSource != nil {
		finalSource = final.LastSource
	}
	return &FailoverResult{
		RecvAt:    recvAt,
		Client:    client,
		Result:    final,
		Source:    finalSource,
		SourceKey: final.LastKey,
		Model:     clientModel,
	}
}

// buildBindCtx 构建会话绑定上下文（会话粘性 / 密钥独占，第 14 条）
//
// 注意这里**不能用 len(session) > 0 作为前置条件**（曾经的写法，已修）：
// 绝大多数客户端根本不发 X-Session-Id 之类的头，session 恒为空 map。
// 若以「有头」为前提，会话粘性对这些客户端**完全失效**——而内容指纹
// （system + 首条 user 的哈希）恰恰就是为「客户端不配合」的场景准备的兜底。
// 现在只要开了粘性就尝试算指纹，算不出来（如空 messages）才自然退化。
func (a *App) buildBindCtx(src, body map[string]any, client *Client, session map[string]string) bindCtx {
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
	fp := ""
	if affinity {
		fp = SessionFingerprint(session, body)
	}
	msgCount := countMsgList(body["messages"])

	// 读取全局会话绑定，供两处使用：
	//   ① 账号层：prepareKeyCandidates 用它锁定绑定账号
	//   ② 成功收尾：CommitSessionRoute 用它算 generation 与迁移原因
	//
	// 为什么在这里读而不是在选源阶段传下来：
	// 选源阶段在 httpsrv 层，bindCtx 在 app 层，跨层传参会让
	// failover 的签名再长一截（它已经有 10 个参数）。而这里读
	// 与选源阶段读的是同一个键，值一致；代价是一次 Redis GET
	// （与旧实现 prepareKeyCandidates 内部的读取次数相同，未增加）。
	var bound *SessionRoute
	if affinity && fp != "" {
		if res := a.SessionRouteGet(client.KeyID, fp); res.Route.Valid() {
			bound = res.Route
		}
	}
	// 安全隔离：绑定的账号只在**同一个源**内有效。
	//
	// source_keys.id 是全局主键，但一个 id 只属于一个源。
	// 若绑定指向源 A、本次却在源 B 上选密钥，把 A 的 keyID 当绑定用
	// 会导致「在 B 上找 A 的账号」——找不到就退回洗牌（浪费一次比较），
	// 更糟的是 SessionBindSet 会把 B 的账号写进 A 的旧键。
	//
	// 因此：绑定源与本次源不一致时，**不把 BoundRoute 传下去**，
	// 但保留它用于「成功收尾时识别这是一次渠道迁移」。
	sameSource := bound.Valid() && bound.SourceID == intOf(src, "id")

	clientModel := ""
	if v, ok := body["model"].(string); ok {
		clientModel = v
	}

	_ = sameSource // 语义见上：BoundRoute 保留用于迁移识别，
	//                账号锁定由 prepareKeyCandidates 内部按 src 自行校验。

	return bindCtx{
		ClientKeyID: client.KeyID,
		SourceID:    intOf(src, "id"),
		Fingerprint: fp,
		MsgCount:    msgCount,
		Affinity:    affinity,
		Exclusive:   exclusive,
		UserID:      uid,
		BoundRoute:  bound,
		ClientModel: clientModel,
	}
}

// retryDeadlineFor 计算本源内挂起等待的截止时刻
//
// 先看还有没有别的源能接：有 → 本源内最多等 0 秒就切备源。
//
// 流式与非流式**一致**挂起（2026-11-23 按需求改）：
//
// 旧实现只有流式才设 retryDeadline，非流式 retryMax 恒为 0 —— 于是同一个
// 上游、同样的 429，流式客户端会等到密钥恢复，非流式客户端立刻拿到 429。
// 用户体感是「同一个模型，有的客户端能用有的不能用」，且非流式调用方
// 往往不实现退避重试，直接失败。
//
// 现在两者共用同一条预算：SourceKeyRetryMax（55s）< 外层 60s。
// 有备源可切时仍是 0 秒（快速切源，不白等），逻辑与流式完全一致。
func (a *App) retryDeadlineFor(src map[string]any, clientModel string, client *Client) time.Time {
	altCount := 0
	if cands := a.SourceCandidates(clientModel, []int{intOf(src, "id")}, SelectCtx{
		KeyType: client.KeyType, UserID: client.UserID, TierMask: &client.EffectiveTierMask, RelayAllowed: client.RelayAllowed, ExtraTierMask: client.ExtraOnlyTierMask(),
	}); len(cands) > 0 {
		altCount = len(cands)
	}
	retryMax := SourceKeyRetryMax
	if altCount > 0 {
		retryMax = 0 // 有备源可切时完全不等待
	}
	if retryMax <= 0 {
		return time.Time{}
	}
	return time.Now().Add(time.Duration(retryMax) * time.Second)
}

// fallbackChain 依次尝试优先源与备源
//
// 严格锁定下**禁止跨源漂移**（2026-11-24）：
//
//	会话粘性锁定的是「主源上的某把密钥」。若主源失败就切备源，备源会
//	用自己的 SourceID 重算绑定键（见 tryBackups 注释），那里必然没有
//	绑定 → 重新随机挑一把 → 从上游看就是「同一段对话换了账号」，正是
//	要消除的风控特征。所以锁定生效时宁可直接失败，也不切源换人。
//
//	只有「本会话尚未绑定」（首次请求）时才允许正常切备源——此时还没
//	有账号可漂移，切源是纯收益。
func (a *App) fallbackChain(ctx context.Context, src, body map[string]any, stream bool,
	clientModel string, client *Client, tierHint *int, keys []map[string]any,
	allowModelSwitch bool, retryDeadline time.Time, bctx bindCtx, sessionLocked bool,
	lastFail **AttemptResult) *FailoverResult {

	// ① 优先源
	if r := a.trySource(ctx, src, body, stream, clientModel, keys, allowModelSwitch, retryDeadline, bctx, lastFail); r != nil {
		a.SourceCooldownClear(intOf(src, "id"))
		r.Client = client
		return r
	}

	// ② 多备源遍历
	if sessionLocked {
		log.Printf("会话锁定: key=%d src=%d fp=%s 主源失败且已锁定账号，跳过备源（不换账号）",
			bctx.ClientKeyID, bctx.SourceID, truncateRunes(bctx.Fingerprint, 8))
		return nil
	}
	if r := a.tryBackups(ctx, src, body, stream, clientModel, client, tierHint, bctx, lastFail); r != nil {
		r.Client = client
		return r
	}
	return nil
}
