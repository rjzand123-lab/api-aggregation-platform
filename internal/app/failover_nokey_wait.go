// 「本轮没有任何密钥可用」时的挂起等待。
//
// ## 为什么需要单独一条等待路径
//
// failover_part4.go 里原有两条出口：
//
//	tried > 0  → suspendAndRetry（真的打过上游、全部 429，按预算挂起重试）
//	tried == 0 → 直接返回 429（一进来就知道没 key 可用）
//
// 第二条的原始理由是「冷却尚未建立时并发请求全部涌入，各自等 22 秒、
// 重试、仍在冷却、再等，累积 54 秒才失败，而客户端拿 Retry-After 自行
// 退避体验更好」。
//
// ## 2026-12-01 生产实测推翻了这个理由
//
//	request_logs 76606–76610（2026-12-01 20:25:41 同一秒，5 条并发）：
//	  src=79 key=NULL 429 attempt_count=0 msgs=46/34/28/349/48
//	  源内密钥均暂不可用（限流冷却），约 60 秒后自动重试
//
// attempt_count=0 说明一个上游请求都没发出去。而当时源 79 有 11 个账号、
// 其中 10 个完全健康 —— 用户体感就是「一个账号被限流，整个会话立刻不可用」。
//
// 真正该等的场景正是这里：**分钟级限流冷却**（默认 60 秒）会自动恢复，
// 等 60 秒后重来一轮就能成功；而客户端（尤其交互式 IDE 插件）收到 429
// 通常直接报错给用户，不会自动重试 60 秒。
//
// ## 与「不打断客户端」的关系
//
// 产品要求（2026-12-01）：「给它挂起不就行了？就不切换呗，只要不打断
// 客户端那边使用就好」。即：会话锁定期间**不换账号**，但也不能立刻失败，
// 而应在服务端等冷却结束。本文件就是这条等待的实现。
package app

import (
	"context"
	"log"
	"time"
)

// noKeyWaitMinSeconds 最小等待粒度（秒）
//
// 取 1：独占占用场景的 RetryAfter 是 2 秒，不能因为粒度过粗而白等。
const noKeyWaitMinSeconds = 1

// suspendNoKeyRound 本轮无密钥可用时挂起等待，返回是否应继续下一轮
//
// 返回 true → 调用方 continue（重新跑一轮候选遍历）
// 返回 false → 调用方 return nil（终态，passFail 已带好 Retry-After 与文案）
func (a *App) suspendNoKeyRound(ctx context.Context, keys []map[string]any,
	passFail *AttemptResult, st keySkipState, retryDeadline time.Time, retryRound *int) bool {

	// 预算为 0（有备源可切，或调用方明确不等待）→ 立即终态，与旧实现一致
	if retryDeadline.IsZero() {
		return false
	}
	remaining := int(time.Until(retryDeadline).Seconds())
	if remaining <= 0 {
		return false
	}

	wait := noKeyWaitSeconds(keys, passFail, st)
	if wait > remaining {
		wait = remaining
	}
	if wait < noKeyWaitMinSeconds {
		wait = noKeyWaitMinSeconds
	}

	*retryRound++
	log.Printf("无可用密钥: 全部在冷却（%s），挂起 %ds 后重试第 %d 轮（预算剩 %ds）",
		skipReasonsText(st), wait, *retryRound, remaining)

	select {
	case <-ctx.Done():
		// 客户端已断开：不再白等，也不再往下走
		return false
	case <-time.After(time.Duration(wait) * time.Second):
	}
	return true
}

// noKeyWaitSeconds 本次该等多久
//
// 优先级：最早恢复的密钥剩余秒 → 独占占用的短等待 → 兜底一分钟。
//
// 用「最早恢复」而不是「最长剩余」：只要有**一个**密钥恢复就能成功，
// 让客户端多等其它密钥的冷却时间没有任何收益。
func noKeyWaitSeconds(keys []map[string]any, passFail *AttemptResult, st keySkipState) int {
	// 只因独占占用而不可用：等 1-3 秒就有机会，不必等满一分钟
	if st.skipBusy > 0 && st.skipCooling == 0 && st.quotaHits == 0 {
		return 2
	}
	// passFail.RetryAfter 已由 noKeyRetryAfter 算好（同一口径，见 failover_round.go）
	if passFail != nil && passFail.RetryAfter > 0 {
		return passFail.RetryAfter
	}
	return KeyCooldownSeconds
}

// skipReasonsText 跳过原因的一行文本（仅日志用）
func skipReasonsText(st keySkipState) string {
	out := ""
	for i, r := range skipReasons(st) {
		if i > 0 {
			out += " + "
		}
		out += r
	}
	if out == "" {
		return "未知原因"
	}
	return out
}
