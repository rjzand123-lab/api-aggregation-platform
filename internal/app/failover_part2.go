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
	sess sessionIdentity,
) *FailoverResult {
	recvAt := time.Now()
	keys := a.SourceKeysEnabled(intOf(src, "id"))

	bctx := a.buildBindCtx(src, client, sess.Fingerprint, sess.MsgCount, clientModel)
	// 预算必须在 bctx 之后算：它要用「会不会切源」来决定等不等，
	// 而会不会切源取决于会话是否已锁定（见 retryDeadlineFor 注释）。
	retryDeadline := a.retryDeadlineFor(src, clientModel, client, keys, bctx)

	var lastFail *AttemptResult

	// 会话是否已锁定某个账号（严格粘性生效的前提）。
	//
	// 在主源尝试**之前**先判定一次，用途是决定「主源失败后要不要切备源」：
	// 已锁定 = 该会话已有稳定账号，切备源会换账号（风控特征）→ 不切。
	// 未锁定 = 首次请求，还没有账号可漂移 → 正常切源是纯收益。
	//
	// 判定逻辑统一在 sessionLockedState（见 failover_bindctx.go）：
	// 与 prepareKeyCandidates 读同一个绑定来源、用同一套解绑口径。
	sessionLocked, _ := a.sessionLockedState(src, bctx, keys)

	// ① 优先源 + ② 多备源遍历
	ipInfo := IPInfoFrom(ctx)
	// 占位行 id（见 logging_pending.go），与 failover_raw.go 同口径挂到结果上
	pendingID := PendingLogIDFrom(ctx)
	if r := a.fallbackChain(ctx, src, body, stream, clientModel, client, tierHint,
		keys, allowModelSwitch, retryDeadline, bctx, sessionLocked, &lastFail); r != nil {
		r.RecvAt = recvAt
		r.IPInfo = ipInfo
		r.SessionFP, r.SessionMsgCount = sess.Fingerprint, sess.MsgCount
		r.PendingLogID = pendingID
		return r
	}

	// 全部失败
	failed := buildAllFailedResult(src, lastFail, recvAt, client, clientModel)
	failed.IPInfo = ipInfo
	failed.SessionFP, failed.SessionMsgCount = sess.Fingerprint, sess.MsgCount
	failed.PendingLogID = pendingID
	return failed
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

// buildBindCtx 已拆到 failover_bindctx.go（本文件曾 238 行，逼近 240 死线）。
// 改造要点：指纹由调用方用客户端**原始请求**算出后传入，不在此重算。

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
func (a *App) retryDeadlineFor(src map[string]any, clientModel string, client *Client, keys []map[string]any, bctx bindCtx) time.Time {
	// 有备源可切时**不等待**：白等十几秒后才发现备源能用，用户体感就是没反应。
	//
	// ★ 2026-12-01 修正：这里原本只看「有没有备源」，没有考虑**会话锁定**。
	// 锁定生效时 fallbackChain 根本不切备源（见 fallbackChain 的 sessionLocked
	// 分支），于是「有备源」这个前提不成立，预算被错误地置 0 →
	// 「全部密钥在冷却」的挂起等待（suspendNoKeyRound）永远不生效，
	// 又退回到「一个账号被限流就整个会话立刻 429」。
	//
	// 因此预算的判定必须与「实际会不会切源」一致：
	// 锁定 → 不切源 → 必须在本源等冷却结束（产品要求：不换账号也不打断客户端）。
	locked, _ := a.sessionLockedState(src, bctx, keys)
	retryMax := SourceKeyRetryMax
	if !locked {
		if cands := a.SourceCandidates(clientModel, []int{intOf(src, "id")}, SelectCtx{
			KeyType: client.KeyType, UserID: client.UserID, TierMask: &client.EffectiveTierMask, RelayAllowed: client.RelayAllowed, ExtraTierMask: client.ExtraOnlyTierMask(),
		}); len(cands) > 0 {
			retryMax = 0
		}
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
			bctx.ClientKeyID, bctx.SourceID, TruncRunes(bctx.Fingerprint, 8))
		return nil
	}
	if r := a.tryBackups(ctx, src, body, stream, clientModel, client, tierHint, bctx, lastFail); r != nil {
		r.Client = client
		return r
	}
	return nil
}
