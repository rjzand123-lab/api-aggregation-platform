// 本文件由 sessionbind.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"time"
)

// KeyLeaseRenewLoop 持有期间定期续期，直到 stop 关闭
//
// 为什么要续期：长回答的流式响应可能持续几分钟，而初始 TTL 只有 600 秒；
// 不续期的话租约中途过期，别的请求就会挤进来用同一把密钥。
//
// 调用方必须在 goroutine 里跑它，并在请求结束时 close(stop)。
func (a *App) KeyLeaseRenewLoop(keyID int, stop <-chan struct{}) {
	if keyID <= 0 {
		return
	}
	t := time.NewTicker(keyLeaseRenewEvery)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			a.Redis.SetEX(keyLeaseKey(keyID), keyLeaseTTL, "1")
		}
	}
}

// ---------------------------------------------------------------- 密钥排序

// orderKeysBySession 按会话绑定重排密钥列表
//
// 语义（对应需求里的「根据会话 id 指定密钥」）：
//   - 该会话已绑定到某把密钥，且该密钥在候选列表里 → **只保留它**
//   - 未绑定 → 保持调用方给的顺序（调用方会再随机打乱）
//
// 为什么是「只保留它」而不是「排到最前」（2026-11-24 修正）：
//
//	旧实现只把绑定密钥排到最前，注释理由是「排最前既保证命中同一账号，
//	又保留不可用时的兜底」。实测这个兜底恰恰是**串号的元凶**：
//
//	  47838 key=470 msgs=82   ← 会话 A 在 470
//	  47841 key=469 msgs=84   ← 会话 A 的下一轮！却落到 469（会话 B 的账号）
//
//	原因：470 被**本会话上一请求**的独占租约占着 → 跳过 → 顺位换到 469。
//	前端文案写的是「同一对话固定用同一密钥」，实现却只是「优先」，文案
//	承诺与行为不符，用户看到的就是「明明开了独立，日志里还是同一个账号」。
//
//	现在改为严格锁定：绑定后该会话只用这把密钥。它暂时不可用（冷却/租约/
//	额度）时本会话**宁可返回 429 让客户端重试**，也不换账号——因为换账号
//	正是上游风控要识别的特征，比一次可重试的失败严重得多。
//
// 唯一例外：绑定的密钥已不在候选里（被停用/删除/换源）→ 返回 nil，
// 由调用方走「未绑定」分支重新随机挑一把并重新绑定，否则该会话会永久失败。
func orderKeysBySession(keys []map[string]any, boundKeyID int) []map[string]any {
	if boundKeyID <= 0 || len(keys) <= 1 {
		return keys
	}
	for _, k := range keys {
		if intOf(k, "id") == boundKeyID {
			return []map[string]any{k}
		}
	}
	return nil // 绑定的密钥已不在候选里：交给调用方重新挑并重绑
}
