// 本文件由 failover.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"context"
	"log"
	"time"
)

// trySourceKeys 尝试源内所有密钥（随机起始、429 挂起重试）
//
// 实现拆在同目录（原函数 591 行，超 50 行硬上限）：
//   - failover_keys.go    —— 候选准备（洗牌 / 会话粘性锁定 / 跳过判定）
//   - failover_attempt.go —— 单密钥尝试（租约 / 400 降级重试 / 结果分类）
//   - failover_round.go   —— 轮次收尾（失败文案 / Retry-After / 挂起重试）
func (a *App) trySourceKeys(
	ctx context.Context,
	src map[string]any,
	keys []map[string]any,
	body map[string]any,
	stream bool,
	clientModel string,
	bctx bindCtx,
	lastFail **AttemptResult,
	retryDeadline time.Time,
) *FailoverResult {
	// 无密钥：回退到老库 api_key 字段（不重试）
	if len(keys) == 0 {
		return a.tryLegacyAPIKey(ctx, src, body, stream, lastFail)
	}

	retryRound := 0
	timeoutFailoverDone := false
	for {
		// 客户端已断开：停止挂起
		select {
		case <-ctx.Done():
			return nil
		default:
		}

		// 本轮候选遍历（洗牌 / 会话锁定 / 单密钥尝试）
		firstResult, tried, st, passFail, roundCodes := a.runOneRound(ctx, src, keys, body, stream, clientModel, bctx)
		if firstResult != nil {
			return firstResult
		}

		// 无响应超时（通常是流式响应头迟迟不返回）后，重试预算可能已被
		// 等待耗尽；若会话又固定在坏账号上，旧链路会直接失败。这里额外给
		// 一轮机会：临时解除本次请求的账号锁定，让其它未冷却账号参与。
		// 整个请求只追加一轮，避免多个账号连续超时时无限循环；成功后仍更新绑定。
		if !timeoutFailoverDone && allowTimeoutFailover(src, stream) &&
			passFail != nil && passFail.NoResponseTimeout {
			hasAlternative := false
			for _, k := range keys {
				if skip, _ := a.keySkippable(src, k); skip == nil {
					hasAlternative = true
					break
				}
			}
			if hasAlternative {
				timeoutFailoverDone = true
				bctx.SkipSessionLock = true
				continue
			}
		}

		// 本轮收尾：全部冷却 / 汇总失败文案
		if a.settleRound(src, body, keys, clientModel, stream, tried, st, passFail, lastFail) {
			return nil
		}

		// 「本轮一个请求都没发出」：全部密钥在冷却中。
		//
		// 与下面的 suspendAndRetry 分开：那条要求 tried>0（真的打过上游），
		// 而这里是「一进来就知道没 key 可用」。旧实现直接返回 429，
		// 生产实测表现为「一个账号被限流 60 秒 → 整个会话连续多个并发请求
		// 全部立即失败」（request_logs 76606–76610，attempt_count 均为 0）。
		//
		// 现在改为：在 retryDeadline 预算内等到最早恢复的密钥，再重来一轮。
		// 预算为 0（有备源可切 / 调用方不等待）时立即返回，行为与旧实现一致。
		if tried == 0 {
			if !a.suspendNoKeyRound(ctx, keys, passFail, st, retryDeadline, &retryRound) {
				return nil
			}
			continue
		}

		// 挂起重试
		if !a.suspendAndRetry(ctx, keys, passFail, st, tried, roundCodes, retryDeadline, &retryRound) {
			return nil
		}
	}
}

// suspendAndRetry 挂起等待后决定是否继续下一轮
//
// 返回 true 表示应 continue（进入下一轮），false 表示调用方应 return nil。
func (a *App) suspendAndRetry(ctx context.Context, keys []map[string]any, passFail *AttemptResult,
	st keySkipState, tried int, roundCodes []int, retryDeadline time.Time, retryRound *int) bool {

	if !shouldRetryRound(tried, roundCodes, retryDeadline) {
		return false
	}
	remaining := int(time.Until(retryDeadline).Seconds())
	if remaining <= 0 {
		return false
	}
	*retryRound++
	wait := a.roundRetryWait(keys, passFail, *retryRound)
	// 额度耗尽/积分用完这类「等到明天才恢复」的冷却：挂起期间不会恢复，
	// 直接放弃等待（否则会白等满 55 秒再返回同一个错误）。
	//
	// 2026-12-05 修复：判据必须看**本轮候选**，不能看全源密钥。
	//
	// 旧写法拿 keys（全源 11 把）算「最早恢复」，只要源里还有一把没冷却，
	// 最早恢复时间就是 0 → 条件不成立 → 继续挂起 → 白等满
	// 55 秒预算才返回同一个 429。而会话粘性锁定时本轮候选只有 1 把，
	// 那把已锁 24 小时，等下去毫无意义。
	//
	// 生产实证（2026-12-05 18:05–18:11）：request_logs 87409/87422/87423/87426
	// 各耗时约 55 秒，前端表现为「对话卡在那里」。
	//
	// 现在：本轮候选**全部**撞了额度冷却（quotaHits >= candTotal）就立刻
	// 放弃等待，快速把 429 交给客户端，由它换密钥或提示用户。
	if st.quotaHits > 0 && st.candTotal > 0 && st.quotaHits >= st.candTotal {
		return false
	}
	if wait > remaining {
		wait = remaining
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(time.Duration(wait) * time.Second):
	}
	return true
}

// logQuotaOrRateLimit 记录日级限流的冷却决策（供排查「为什么这个账号被锁了」）
func logQuotaOrRateLimit(kind string, keyID, srcID, sec, retryAfter int) {
	log.Printf("%s：key=%d src=%d 冷却 %ds（Retry-After=%ds），不再按 60 秒循环重打",
		kind, keyID, srcID, sec, retryAfter)
}

// runOneRound 遍历一遍本轮候选密钥
//
// 返回 (提前成功的最终结果, 本轮统计)。若 firstResult 非空，调用方应立即返回它
// （成功 / 400 短路 / 流式已输出三种情况都算「本轮定局」）。
func (a *App) runOneRound(ctx context.Context, src map[string]any, keys []map[string]any, body map[string]any,
	stream bool, clientModel string, bctx bindCtx) (*FailoverResult, int, keySkipState, *AttemptResult, []int) {

	cand := a.prepareKeyCandidates(src, keys, bctx)

	tried := 0
	// candTotal 记「本轮实际参与判定的候选数」而不是 keys 总数：
	// 会话锁定时候选只有一个，此时「全部账号积分用完」的说法必须基于这一个，
	// 不能拿整源 11 个账号去比对（否则永远判不出「全部」，文案会变得模棱两可）。
	st := keySkipState{candTotal: len(cand.shuffled)}
	var passFail *AttemptResult
	var roundCodes []int
	netFail := 0

	for _, sk := range cand.shuffled {
		// 跳过判定：连续失败降级 / 限流冷却 / 额度耗尽 / 积分用完
		if skip, skipWhy := a.keySkippable(src, sk); skip != nil {
			st.record(skipWhy)
			if passFail == nil {
				passFail = skip
			}
			continue
		}

		// 单密钥尝试（含租约、400 降级重试）
		at, outcome := a.tryOneKey(ctx, src, sk, body, stream, clientModel, bctx, cand.lockedKeyID)
		if outcome == outcomeFailed && at != nil && at.HTTP == 429 &&
			at.Error == "该账号正在处理其它请求（密钥独占中）" {
			st.skipCnt++
			st.skipBusy++
			if passFail == nil {
				passFail = at
			}
			continue
		}
		if at == nil {
			// 密钥解密失败：不计入 tried，继续下一把
			continue
		}

		tried++

		// 结果分发（见 dispatchOutcome）
		var done *FailoverResult
		var stop bool
		done, stop, passFail = a.dispatchOutcome(src, sk, at, outcome, passFail, &st, &roundCodes, &netFail)
		if done != nil {
			return done, tried, st, passFail, roundCodes
		}
		if stop {
			break
		}
	}
	return nil, tried, st, passFail, roundCodes
}

// tryLegacyAPIKey 无密钥时回退到老库 api_key 字段（单次，不重试）
func (a *App) tryLegacyAPIKey(ctx context.Context, src, body map[string]any, stream bool, lastFail **AttemptResult) *FailoverResult {
	keyPlain := a.KeyDecrypt(strOf(src, "api_key"))
	if keyPlain == "" {
		return nil
	}
	at := a.attempt(ctx, src, nil, keyPlain, body, stream)
	if at.OK {
		return &FailoverResult{Result: at, Source: src}
	}
	*lastFail = at
	return nil
}
