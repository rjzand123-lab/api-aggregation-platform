// 源彻底失败后的冷却回写（源级冷却策略）。
//
// 从 failover_part5.go 拆出（该文件原 201 行）。拆分依据：本文件只回答「失败之后
// 这个源要不要锁、锁多久、锁到什么时候」——判定依据是额度/401/403/5xx/限流四类
// 上游事实，与请求怎么发出去无关。
package app

import (
	"log"
)

// cooldownOnFailure 源彻底失败后的冷却回写
//
// 只有限流 / 401 / 403 / 5xx 才冷却；400 参数错、http=0 网络错不冷却
// （参数错是客户端问题，网络错已经在密钥层处理过，冷却源会让好源被长期误封）。
func (a *App) cooldownOnFailure(src map[string]any, fail *AttemptResult) {
	if fail == nil {
		return
	}
	srcID := intOf(src, "id")
	switch {
	case fail.QuotaExhausted:
		// 额度耗尽**不在源级冷却**：密钥级已经按「刷新时刻」冷却了，
		// 而源级冷却的语义是「这个源本身坏了」。若也把源锁到明天，
		// 同源其它还有额度的账号（多账号渠道）会被一并砍掉。
		// 这里只留痕（供后台展示），不设 cooldown_until。
		until := a.QuotaResetAt(src).Format("2006-01-02 15:04:05")
		a.DB.Exec("UPDATE api_sources SET quota_exhausted_until = ? WHERE id = ?", until, srcID)
		a.l1.del("sources_enabled")
		// 单账号额度耗尽只冷却该账号；只有全账号都不可用时才锁源，
		// 且锁到最早恢复时刻，避免时间一到又空打上游。
		if sec, all := a.sourceEarliestRecovery(src); all {
			a.SourceCooldownMark(srcID, sec, "额度耗尽")
		}
	case UpstreamQueueSignal(fail.Body, []byte(fail.Error)).Queued:
		// 排队是账号级短时事实：单账号排队只冷却该账号（已在 classifyFailure
		// 里按上游秒数写好），不锁源、更不能判「凭据失效」。
		// 只有全源账号都在冷却时才短暂锁源，且锁到最早恢复时刻。
		if sec, all := a.sourceEarliestRecovery(src); all {
			if sec > queueMaxWait {
				sec = queueMaxWait
			}
			a.SourceCooldownMark(srcID, sec, "上游排队")
		} else {
			log.Printf("源%d 单账号排队，仅冷却该账号，不锁整源", srcID)
		}
	case fail.HTTP == 401 || fail.HTTP == 403:
		// 同样 403，性质可能完全不同，冷却时长要区分：
		//
		//   a) 凭据真失效（Key 被撤销/写错）→ 长冷却，等管理员换 Key
		//   b) 账号未完成验证/未实名/额度需激活 → 换 Key 也没用，
		//      问题在账号面板侧，冷却多久都是白等，反而不必要地砍掉一个兜底源
		//
		// 实测案例（2026-11-22，源「麦块」#75）：上游返回
		//   403「免费会员需要先验证 QQ 才能调用模型」
		// 按旧逻辑一律冷却 1800 秒（30 分钟），而 deepseek-flash 只有 5 个源兜底，
		// 砍掉一个就少了 20% 容量，期间更容易 503。
		// 这类 403 给短冷却即可：验证完成后立刻恢复，也让管理员能持续看到它失败。
		//
		// 2026-12-04 修复：401/403 是账号级事实，不再无条件锁整源。
		// 多账号渠道（如 WorkBuddy 11 个账号）里一把坏 key 会把其它仍有
		// 积分的账号一起砍掉 30 分钟，请求被迫落到 priority 更低的渠道。
		// 只有源内所有启用账号都不可用时，才判定为“整源凭据失效”。
		// 先判范围，再定时长：单账号 401/403 一律只冷却该账号；
		// 只有全源都不可用时，才按“待验证 120 秒 / 凭据失效 30 分钟”锁源。
		if !a.sourceAuthFailureCoolsWholeSource(src) {
			log.Printf("源%d 单账号认证失败，仅冷却该账号，不锁整源", srcID)
			break
		}
		if isAccountVerification403(fail.Body) {
			a.SourceCooldownMark(srcID, 120, "账号待验证")
		} else {
			a.SourceCooldownMark(srcID, sourceCooldownAuthSeconds, "凭据失效")
		}
	case fail.HTTP >= 500:
		sec := a.SourceCooldownSeconds(srcID, 0)
		a.SourceCooldownMark(srcID, sec, "上游故障")
	case RateLimitCodes(src)[fail.HTTP]:
		// 限流冷却：分钟级固定 ≤60 秒，**不走 60/300/900 退避阶梯**；
		// 日级限流则按上游要求长锁（2026-11-23 修复封号风险）。
		//
		// 为什么分钟级不能走阶梯（PHP 侧实测结论）：限流 1~2 分钟即恢复；
		// 密钥级冷却已精确到「下一分钟窗口」，源级只需短冷却即可。走阶梯会让
		// 同一源连续几次限流后被锁死 5~15 分钟，而本项目常见「一个模型只有
		// 1 个源」的部署形态，锁源等于整个模型不可用。
		//
		// 但日级限流必须长锁：60 秒后重打 24 小时限流的源，等于持续冲击
		// 已被限制的账号，实测后果是封号。
		// 限流是账号级事实：单账号 429 只冷却该账号（key 级 60 秒），
		// 不锁源。只有全账号都不可用时才锁源，并锁到最早恢复时刻。
		sec, all := a.sourceEarliestRecovery(src)
		if !all {
			log.Printf("源%d 单账号限流，仅冷却该账号，不锁整源", srcID)
			break
		}
		if sec <= 0 {
			sec = 60
		}
		if isLongRateLimit(fail.RetryAfter, fail.Body) {
			// 日级：锁到最早恢复时刻（qcd 已按签到/刷新时刻写入）
			if sec > 86400 {
				sec = 86400
			}
			if sec < 1 {
				sec = 1
			}
			a.SourceCooldownMark(srcID, sec, "日级限流 HTTP "+Itoa(fail.HTTP))
			break
		}
		if sec > 60 {
			sec = 60
		}
		if sec < 1 {
			sec = 1
		}
		a.SourceCooldownMark(srcID, sec, "限流 HTTP "+Itoa(fail.HTTP))
	}
}
