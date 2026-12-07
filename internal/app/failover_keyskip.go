// 源内密钥的「跳过判定」与「独占租约」。
//
// 从 failover_keys.go 按职责拆出（该文件超过 200 行目标线，且这里的两个函数
// 属于不同关注点：一个是「这一把要不要跳过」，一个是「这一把能不能独占」）。
//
// 关联：failover_keys.go（候选准备/洗牌/会话锁定）、failover_attempt.go（真正发请求）、
// relaycreditrecover.go（积分恢复时刻的唯一来源）。
package app

// findKeyByID 在候选里按 id 找密钥行（找不到返回 nil）
//
// 用途：会话绑定只存 key id，要判它的积分状态必须拿回整行去解密凭据。
func findKeyByID(keys []map[string]any, keyID int) map[string]any {
	if keyID <= 0 {
		return nil
	}
	for _, k := range keys {
		if intOf(k, "id") == keyID {
			return k
		}
	}
	return nil
}

// keyCreditExhausted 该密钥（反代账号）是否因「积分用完」不可用
//
// 与 keySkippable 里的同一判定共用 relayStateOf + RelayCreditRecover：
// 会话绑定要不要解绑、主源失败要不要切备源，都必须用同一个口径，
// 否则会出现「候选里解绑了、切源判断里还当锁定」的自相矛盾。
func (a *App) keyCreditExhausted(src map[string]any, keys []map[string]any, keyID int) bool {
	if src == nil || keyID <= 0 {
		return false
	}
	sk := findKeyByID(keys, keyID)
	if sk == nil {
		return false
	}
	st, ok := a.relayStateOf(src, sk)
	if !ok {
		return false
	}
	return a.RelayCreditRecover(src, st, a.Now()) > 0
}

// keySkippable 判定该密钥本轮是否应跳过
// （连续失败降级 / 限流冷却 / 额度耗尽 / 积分用完）
//
// 返回 (是否跳过, 用于失败文案的占位结果)；调用方负责累加 keySkipState。
//
// src 用于反代账号的积分判定：要读 quota_reset_hour 才能算出恢复时刻。
// 非反代源传 nil 即可（那些源没有账号积分概念，下面会跳过该项）。
func (a *App) keySkippable(src, sk map[string]any) (*AttemptResult, string) {
	keyID := intOf(sk, "id")

	// 连续失败超限：自动降级跳过
	if intOf(sk, "consecutive_fail") >= SourceKeyMaxFail {
		return &AttemptResult{
			Error: "key id=" + Itoa(keyID) + "（" + strOf(sk, "note") + "）连续失败 " +
				Itoa(intOf(sk, "consecutive_fail")) + " 次已降级",
		}, "degraded"
	}
	// 已撞过限流：跳过。时长按源可配（默认 60 秒）。
	if a.KeyCooldownActive(keyID) {
		return &AttemptResult{
			HTTP: 429, Error: "密钥正在限流冷却",
			RetryAfter: a.KeyCooldownSec(src),
		}, "cooling"
	}
	// 今日额度已耗尽：直接越过。
	//
	// 2026-12-04：改走 quotaCooldownForAccount —— 反代账号的积分一旦
	// 恢复（签到成功/充值到账），立即清除 qcd 并放行，不再死等 24 小时。
	// 非反代账号仍按 qcd 剩余时间跳过。
	if active, sec := a.quotaCooldownForAccount(src, sk); active {
		if sec <= 0 {
			sec = 60
		}
		return &AttemptResult{
			HTTP: 429, Error: "该账号今日额度已用完，等待刷新",
			RetryAfter: sec,
		}, "quota"
	}
	// 反代账号积分用完：直接越过该账号。
	//
	// 这条判定此前**从未生效**——skipNoCredit 字段与 allNoCreditOrQuota 的
	// 文案都写好了，但没有任何地方给它赋值，转发链路也根本不读积分。
	// 结果是「余额 0 的账号照常被选中、每次都打上游拿 402」，既浪费
	// 一次往返、又让上游看到无谓的失败请求。
	if src != nil {
		if st, ok := a.relayStateOf(src, sk); ok {
			if sec := a.RelayCreditRecover(src, st, a.Now()); sec > 0 {
				// 文案带出真实等待时长，方便管理员判断是签到未到还是额度未刷新
				return &AttemptResult{
					HTTP: 429, Error: "该账号积分已用完，" + cooldownWaitText(sec) + "后恢复",
					RetryAfter: 60,
				}, "ncredit"
			}
		}
	}
	return nil, ""
}

// acquireKeyLease 抢密钥独占租约
//
// 返回 (busy, release)：busy 非空表示该密钥正被其它请求占用；
// release 非空时调用方必须 defer 它（释放租约并停止续期）。
//
// 「正在被使用」用 Redis 租约表达（SetNX 抢，TTL 兜底，持有期间续期）。
// 目的：避免并发请求同时打在同一个账号上，把该账号的每日额度迅速打满
// （WorkBuddy 这类一天有限额的渠道尤其明显）。
//
// 锁定密钥豁免独占（2026-11-24）：
//
// 独占的本意是「避免并发请求把同一账号额度打满」。但会话被
// 严格锁定后，同一会话的连续请求**必须**用同一把密钥——若还
// 按独占拒绝，就会变成「自己上一个请求的租约挡住自己」，只能
// 空等 429，而换账号又是绝对不允许的。两害相权，这里放行。
//
// 代价可接受：被豁免的只是「同一会话的串行请求」，同一会话
// 本身就是串行发起的，不会真的并发打爆额度；其它会话的请求
// 仍受独占保护，不会来抢这把。
func (a *App) acquireKeyLease(keyID int, exclusive bool, lockedKeyID int) (*AttemptResult, func()) {
	if !exclusive {
		return nil, nil
	}
	exempt := lockedKeyID > 0 && keyID == lockedKeyID
	if exempt {
		return nil, nil
	}
	if !a.KeyLeaseAcquire(keyID) {
		return &AttemptResult{
			HTTP: 429, Error: "该账号正在处理其它请求（密钥独占中）",
			RetryAfter: 2,
		}, nil
	}
	stop := make(chan struct{})
	// 长回答/流式可能持续数分钟，租约要一直续着，否则中途被别的请求挤进来
	go a.KeyLeaseRenewLoop(keyID, stop)
	return nil, func() {
		close(stop)
		a.KeyLeaseRelease(keyID)
	}
}
