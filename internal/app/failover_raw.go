// 故障转移的「原始请求」接入层（2026-11-30 架构改造 · 阶段 1）
//
// ## 为什么单独一个文件
//
// ProxyWithFailover 的签名被两个 handler 调用（chat.go:95、chat_part3.go:159），
// 直接改签名会同时影响两条链路。本文件新增一个**并行的**入口：
//
//	ProxyWithFailoverRaw(ctx, raw, src, upBody, ...)   ← 新路径，带原始快照
//	ProxyWithFailover(ctx, src, body, ...)             ← 旧路径，保持兼容
//
// 新路径把 RawRequest 一路带到 tryBackups / trySource，使备用源能
// 「从原始请求重新构建」，而不是 copyMap(主源已处理的 body)。
//
// ## 切换方式
//
// handler 侧建立 RawRequest 后调用新入口即可。旧入口保留给
// 尚未改造的调用点（如 source_test 类路径），行为完全不变。
package app

import (
	"context"
	"log"
	"time"
)

// ProxyWithFailoverRaw 带原始请求快照的故障切换
//
// 与 ProxyWithFailover 的唯一区别：多一个 raw 参数，且它会被传到
// tryBackups，使备用源从 raw 重新构建请求。
//
// upBody 仍是主源已构建好的请求体——主源直接用它发送（省一次重建），
// 只有**切换**到其他源/模型时才用 raw 重建。这样既保证了正确性，
// 又不给主源路径增加额外开销。
func (a *App) ProxyWithFailoverRaw(
	ctx context.Context,
	raw *RawRequest,
	src map[string]any,
	upBody map[string]any,
	stream bool,
	clientModel string,
	client *Client,
	tierHint *int,
	allowModelSwitch bool,
	sess sessionIdentity,
) *FailoverResult {
	recvAt := time.Now()
	keys := a.SourceKeysEnabled(intOf(src, "id"))

	// ★ 会话身份用调用方传入的 sess（由客户端原始请求算出），
	// **不用 upBody 重算**：upBody 已经过上下文裁剪，裁剪后 messages
	// 与原始请求不同 → 指纹漂移 → 读写不到同一个绑定键
	// （详见 failover_bindctx.go 文件头）。
	bctx := a.buildBindCtx(src, client, sess.Fingerprint, sess.MsgCount, clientModel)
	// 预算在 bctx 之后算：锁定时不切源，必须在本源等冷却结束（见 retryDeadlineFor）。
	retryDeadline := a.retryDeadlineFor(src, clientModel, client, keys, bctx)

	var lastFail *AttemptResult

	sessionLocked, _ := a.sessionLockedState(src, bctx, keys)

	ipInfo := IPInfoFrom(ctx)
	// 入口占位行 id（见 logging_pending.go）：四条输出路径写日志都用它回填同一行
	pendingID := PendingLogIDFrom(ctx)
	if r := a.fallbackChainRaw(ctx, raw, src, upBody, stream, clientModel, client, tierHint,
		keys, allowModelSwitch, retryDeadline, bctx, sessionLocked, &lastFail); r != nil {
		r.RecvAt = recvAt
		r.IPInfo = ipInfo
		r.SessionFP, r.SessionMsgCount = sess.Fingerprint, sess.MsgCount
		r.PendingLogID = pendingID
		return r
	}
	failed := buildAllFailedResult(src, lastFail, recvAt, client, clientModel)
	failed.IPInfo = ipInfo
	failed.SessionFP, failed.SessionMsgCount = sess.Fingerprint, sess.MsgCount
	failed.PendingLogID = pendingID
	return failed
}

// fallbackChainRaw 与 fallbackChain 同构，但把 raw 传给备源遍历
func (a *App) fallbackChainRaw(ctx context.Context, raw *RawRequest, src, body map[string]any, stream bool,
	clientModel string, client *Client, tierHint *int, keys []map[string]any,
	allowModelSwitch bool, retryDeadline time.Time, bctx bindCtx, sessionLocked bool,
	lastFail **AttemptResult) *FailoverResult {

	// ① 优先源：直接用已构建好的 body，不重建
	if r := a.trySource(ctx, src, body, stream, clientModel, keys, allowModelSwitch, retryDeadline, bctx, lastFail); r != nil {
		a.SourceCooldownClear(intOf(src, "id"))
		r.Client = client
		return r
	}

	// ② 多备源遍历：每个备源都从 raw 重新构建
	if sessionLocked {
		log.Printf("会话锁定: key=%d src=%d fp=%s 主源失败且已锁定账号，跳过备源（不换账号）",
			bctx.ClientKeyID, bctx.SourceID, TruncRunes(bctx.Fingerprint, 8))
		return nil
	}
	if r := a.tryBackupsRaw(ctx, raw, src, stream, clientModel, client, tierHint, bctx, lastFail); r != nil {
		r.Client = client
		return r
	}
	return nil
}

// tryBackupsRaw 多备源遍历（每源从原始请求重建）
//
// 与 tryBackups 的关键差异：
//
//	旧：backupBody := copyMap(body); backupBody["model"] = SourceMapModel(next, clientModel)
//	    → 继承主源的裁剪结果、max_tokens 封顶、tools 归一、thinking 注入
//
//	新：at := a.BuildAttemptRequest(...) 从 raw 深拷贝重建
//	    → 每源用自己的能力重新算预算与输出限制
//
// 这是本次改造的核心修复点：备用源不再继承主源的处理产物。
func (a *App) tryBackupsRaw(ctx context.Context, raw *RawRequest, src map[string]any, stream bool,
	clientModel string, client *Client, tierHint *int, bctx bindCtx,
	lastFail **AttemptResult) *FailoverResult {

	tried := []int{intOf(src, "id")}
	max := a.FailoverMaxSources()
	attemptNo := 1

	for len(tried) <= max {
		cands := a.SourceCandidates(clientModel, tried, SelectCtx{
			KeyType: client.KeyType, UserID: client.UserID, TierMask: &client.EffectiveTierMask,
			RelayAllowed: client.RelayAllowed, ExtraTierMask: client.ExtraOnlyTierMask(),
			TierHint: tierHint,
		})
		if len(cands) == 0 {
			break
		}
		next := cands[0]
		tried = append(tried, intOf(next, "id"))
		attemptNo++

		// ★ 从原始请求独立构建（不再 copyMap 上一次的产物）
		built := a.BuildAttemptRequest(AttemptBuildInput{
			Raw:           raw,
			Source:        next,
			ClientModel:   clientModel,
			Key:           keyOf(client),
			AttemptNumber: attemptNo,
		})
		if built.Reject != "" {
			// 该备源无法容纳这份请求（如 system 超预算）：换下一个备源
			continue
		}

		keys := a.SourceKeysEnabled(intOf(next, "id"))
		nextBctx := bctx
		nextBctx.SourceID = intOf(next, "id")

		r := a.trySource(ctx, next, built.Body, stream, clientModel, keys, false, time.Time{}, nextBctx, lastFail)
		if r != nil {
			a.SourceCooldownClear(intOf(next, "id"))
			r.Switched = true
			r.AttemptBody = built.Body
			r.AttemptIdentity = built.Identity
			if r.Model == "" {
				r.Model = clientModel
			}
			return r
		}
	}
	return nil
}
