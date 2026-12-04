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
	if a.KeyCooldownActive(keyID) {
		return true
	}
	if a.QuotaCooldownActive(keyID) {
		return true
	}
	return a.keyCreditExhausted(src, keys, keyID)
}
