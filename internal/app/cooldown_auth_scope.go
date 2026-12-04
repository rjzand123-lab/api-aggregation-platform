// 源级认证失败冷却的范围判定（2026-12-04 修复）。
//
// 背景：WorkBuddy（源 79）有 11 个账号，其中一把 key 返回 401/403 后，
// cooldownOnFailure 只看“最后一次失败”的 HTTP 状态，直接把整个源锁
// 30 分钟（sourceCooldownAuthSeconds）。同源其它仍有积分的账号被一并
// 跳过，请求全部落到 Trae（源 66），表现为“priority 更高的渠道反而不被
// 使用”。
//
// 语义：401/403 是**账号级**事实，不是源级事实。只有当该源所有启用账号
// 都不可用时，才把整个源判为“凭据失效”；只要还有一把账号没被判为不可
// 用，就只保留该账号的 key 级冷却，不锁源。
package app

// sourceAuthFailureCoolsWholeSource 认证失败是否应冷却整个源
//
// 无 DB / 无启用账号时返回 true：没有独立账号的源，401 就是源本身失效，
// 沿用旧行为，避免把真正的坏源放出去反复打上游。
func (a *App) sourceAuthFailureCoolsWholeSource(src map[string]any) bool {
	if a == nil || a.DB == nil {
		return true
	}
	srcID := intOf(src, "id")
	if srcID <= 0 {
		return true
	}
	keys := a.SourceKeysEnabled(srcID)
	if len(keys) == 0 {
		return true
	}
	return shouldCoolSourceOnAuthFailure(keys, func(id int) bool {
		return a.keyUnavailableForRouting(src, keys, id)
	})
}

// shouldCoolSourceOnAuthFailure 纯函数：所有账号都不可用才冷却整源
//
// 拆成纯函数是为了可测试：单账号 401 必须返回 false（不锁源），
// 全账号不可用才返回 true（锁源）。这是本次修复的核心回归点。
//
// 空列表返回 true：调用方已用“无启用账号”表达“没有可用的独立账号”，
// 此时没有理由把源排除在冷却之外。
func shouldCoolSourceOnAuthFailure(keys []map[string]any, unavailable func(int) bool) bool {
	if len(keys) == 0 {
		return true
	}
	for _, sk := range keys {
		id := intOf(sk, "id")
		if id <= 0 || !unavailable(id) {
			return false
		}
	}
	return true
}

// keyUnavailableForRouting 该账号当前是否已被判定为不可路由
//
// 口径与 keySkippable 保持一致：限流冷却 / 额度耗尽 / 积分用完都算
// “当前不可用”。刚失败的 401 账号已经在 classifyFailure 里进了 key
// 级冷却，所以它会计入不可用；同源其它未尝试的账号不在冷却，函数返回
// false，源不会被锁。
func (a *App) keyUnavailableForRouting(src map[string]any, keys []map[string]any, keyID int) bool {
	if keyID <= 0 {
		return true
	}
	sk := findKeyByID(keys, keyID)
	if sk == nil {
		return true
	}
	return a.keyRecoveryRemaining(src, sk) > 0
}

// earliestRecovery 纯函数：一组账号里最早恢复的剩余秒数
//
// 返回 (0, false) 表示至少有一个账号当前可用（不应锁源）；
// 返回 (sec, true) 表示全部账号都不可用，sec 为最早恢复的剩余秒数。
//
// 拆成纯函数便于测试：源级锁定时长必须取“最早恢复”，
// 而不是固定 30 分钟——否则时间一到，所有账号仍不可用，又会空打上游。
func earliestRecovery(keys []map[string]any, remaining func(map[string]any) int) (int, bool) {
	if len(keys) == 0 {
		return 0, false
	}
	min := -1
	for _, sk := range keys {
		rem := remaining(sk)
		if rem <= 0 {
			return 0, false
		}
		if min < 0 || rem < min {
			min = rem
		}
	}
	if min < 0 {
		return 0, false
	}
	return min, true
}

// keyRecoveryRemaining 该账号当前不可用的剩余秒数（0 = 可用）
//
// 取三种账号级冷却的最晚恢复时间：
//   - KeyCooldownRemaining：限流 / 401 / 403 的短冷却
//   - QuotaCooldownRemaining：额度耗尽到刷新时刻
//   - RelayCreditRecover：积分用完到签到/刷新时刻
//
// 一个账号可能同时命中多种，取最大值才是它真正可用的时刻。
func (a *App) keyRecoveryRemaining(src, sk map[string]any) int {
	if a == nil || sk == nil {
		return 0
	}
	keyID := intOf(sk, "id")
	if keyID <= 0 {
		return 0
	}
	rem := a.KeyCooldownRemaining(keyID)
	if q := a.QuotaCooldownRemaining(keyID); q > rem {
		rem = q
	}
	if src != nil {
		if st, ok := a.relayStateOf(src, sk); ok {
			if c := a.RelayCreditRecover(src, st, a.Now()); c > rem {
				rem = c
			}
		}
	}
	return rem
}

// sourceEarliestRecovery 源内所有启用账号都不可用时的最早恢复秒数
//
// 返回 (0, false)：至少有一个账号当前可用，源不应锁定。
// 返回 (sec, true)：全部账号不可用，sec 为最早恢复的剩余秒数（>=1）。
func (a *App) sourceEarliestRecovery(src map[string]any) (int, bool) {
	if a == nil || a.DB == nil {
		return 0, false
	}
	srcID := intOf(src, "id")
	if srcID <= 0 {
		return 0, false
	}
	keys := a.SourceKeysEnabled(srcID)
	if len(keys) == 0 {
		return 0, false
	}
	sec, all := earliestRecovery(keys, func(sk map[string]any) int {
		return a.keyRecoveryRemaining(src, sk)
	})
	if !all {
		return 0, false
	}
	if sec < 1 {
		sec = 1
	}
	if sec > 86400 {
		sec = 86400
	}
	return sec, true
}

// quotaCooldownForAccount 该账号的额度冷却是否仍应拦住请求
//
// 与单纯的 QuotaCooldownActive 不同：反代账号的积分一旦恢复（签到成功），
// 立即清除 qcd 并放行，避免“签到拿到额度了，却还要等 24 小时”。
//
// 返回 (active, retrySec)：
//   - active=true：仍应跳过，retrySec 为建议的 Retry-After
//   - active=false：不应跳过
func (a *App) quotaCooldownForAccount(src, sk map[string]any) (bool, int) {
	if a == nil || sk == nil {
		return false, 0
	}
	keyID := intOf(sk, "id")
	if !a.QuotaCooldownActive(keyID) {
		return false, 0
	}
	if src != nil {
		if st, ok := a.relayStateOf(src, sk); ok && st.CreditsRemain != nil {
			// 积分已经恢复（签到成功/充值到账）：qcd 是过期状态，立即清除。
			if *st.CreditsRemain > 0 {
				a.QuotaCooldownClear(keyID)
				return false, 0
			}
			if sec := a.RelayCreditRecover(src, st, a.Now()); sec > 0 {
				return true, sec
			}
		}
	}
	sec := a.QuotaCooldownRemaining(keyID)
	if sec <= 0 {
		sec = 60
	}
	return true, sec
}
