// 本文件由 failover.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"context"
	"time"
)

// isClientFaultCode 该状态码是否属于「客户端请求本身有问题」
//
// 400 已在调用点短路；这里再列出同族的 422（语义校验失败）与 413（请求体过大）：
// 它们都是「改请求才有用」，换密钥/等待都不会变好。
// 401/403 刻意**不**算客户端错：换一把 key 常常就好了。
func isClientFaultCode(code int) bool {
	switch code {
	case 400, 413, 422:
		return true
	}
	return false
}

// isUpstreamNonClientError 是否属于「上游侧临时问题」，应当换密钥重试
//
// 覆盖：鉴权失败（换 key 可能有效）、上游 5xx、网络无响应（http=0）、
// 以及 404（该密钥所属账号未开通此模型——同一源的其它 key 可能开通了）。
// 明确排除客户端参数错误（见 isClientFaultCode）。
func isUpstreamNonClientError(code int) bool {
	if code == 0 {
		return true // 网络错误/无响应
	}
	if isClientFaultCode(code) {
		return false
	}
	if code == 401 || code == 403 || code == 404 {
		return true
	}
	return code >= 500
}

// attempt 单次上游请求
// firstKeyID 取密钥列表首项的 id（仅用于诊断日志；空列表返回 0）
func firstKeyID(keys []map[string]any) int {
	if len(keys) == 0 {
		return 0
	}
	return intOf(keys[0], "id")
}

func (a *App) attempt(ctx context.Context, src map[string]any, sk map[string]any, keyPlain string, body map[string]any, stream bool) *AttemptResult {
	// 源级分钟限流计数：**只在这里计数**，这是唯一真正发往上游的出口。
	//
	// 不能放在选源阶段（SourceCandidates 遍历候选时）：那里每遍历一个源就会
	// 记一次，等于「一次用户请求消耗 N 个源的配额」，兜底源越多耗尽越快，
	// 最终所有源同时越线 → 503「没有可用的 API 源」。
	// 详见 cooldown.go 的 SourceRateLimited 注释。
	a.RateHitSource(intOf(src, "id"))
	// WorkBuddy 等渠道需要 key id 才能把刷新后的 token 回写到对应 source_keys 行
	if sk != nil {
		src = copyMap(src)
		src["_key_id"] = intOf(sk, "id")
	}
	up, err := a.BuildRequest(src, keyPlain, body, stream)
	if err != nil {
		return &AttemptResult{Error: err.Error()}
	}
	// 尝试计数（2026-11-30 修复 P0-4）：必须在真正发出请求前累加。
	//
	// 放在 BuildRequest 之后：构建失败不算一次上游尝试（请求根本没出去）。
	// 放在 ForwardOnceCtx 之前：与「实际发出的上游请求数」严格一一对应，
	// 含换密钥、换源、400 降级重试——这正是 attempt_count 的语义。
	//
	// 改造前 QualityBag.Attempt() 定义后从未被调用，生产 2306 条记录
	// attempt_count 全为 0（见 attempt_counter.go 注释）。
	attemptCount(ctx)
	sentAt := time.Now()
	res := a.ForwardOnceCtx(ctx, src, up, stream)
	respAt := time.Now()
	at := &AttemptResult{
		OK:         res.Err == nil && res.HTTP >= 200 && res.HTTP < 300,
		HTTP:       res.HTTP,
		Body:       res.Body,
		RetryAfter: res.RetryAfter,
		Duration:   res.Duration,
		SentAt:     sentAt,
		RespAt:     respAt,
	}
	// 保留实际发往上游的请求体，供 payload_log 落盘排查。
	//
	// 2026-11-23 修复（Bug：后台开了「请求载荷落盘」，有的请求能看原始请求、
	// 有的不能）：此前只在 `!at.OK`（失败）时赋值，于是**成功的请求 Body 恒为
	// nil** → LogRequest 里 body/errBody 都是 nil → PayloadWrite 直接返回空
	// → payload_path 为空 → 列表里没有「查看请求」按钮。
	// 表现就是「失败的能看、成功的一律不能看」，而排查问题时最需要看的
	// 恰恰是成功请求到底发了什么参数。
	//
	// 代价控制：只有开关打开时才保留（开关关闭时保留纯属浪费内存，
	// 此时日志只写库里截断的错误体）；且只保留本次请求的一份引用，
	// 请求结束即释放，不是常驻。
	if !at.OK || a.PayloadLogEnabled() {
		at.Payload = up.Payload
	}
	if res.Err != nil {
		at.Error = res.Err.Error()
		at.OK = false
	}
	// 上游业务码：只有失败时才解析（成功响应的 body 里也有 code 字段，
	// 但那是正常响应结构，解析它没有意义且会误判）。
	if !at.OK {
		at.UpstreamCode, at.UpstreamCodeNorm = UpstreamCodePair(res.Body)
	}
	if res.StreamBody != nil {
		at.StreamBody = res.StreamBody
		// 2xx 但流式尚未产出：由上层读取时再判定 no_content
	}
	return at
}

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
		sec := fail.RetryAfter
		if isLongRateLimit(fail.RetryAfter, fail.Body) {
			// 日级：按上游要求锁（上限 24 小时），不再压到 60 秒
			if sec <= 0 {
				sec = a.QuotaCooldownSeconds(src) // 上游没给时间 → 锁到下次刷新
			}
			if sec > 86400 {
				sec = 86400
			}
			if sec < 1 {
				sec = 1
			}
			a.SourceCooldownMark(srcID, sec, "日级限流 HTTP "+itoa(fail.HTTP))
			break
		}
		if sec <= 0 {
			sec = 60
		}
		if sec > 60 {
			sec = 60
		}
		if sec < 1 {
			sec = 1
		}
		a.SourceCooldownMark(srcID, sec, "限流 HTTP "+itoa(fail.HTTP))
	}
}
