// 共享号优先排序与会话粘性的取舍（2026-12-11；2026-12-15 改为共享号不参与粘性锁定）。
// 共享号是先用先弃的临时号：候选里有共享号时本轮不锁定，每次在共享号里随机挑一个。
// 共享号全部不可用（冷却/降级/额度）→ keySkippable 逐个跳过，自然落到普通账号。
// 优先级 > 共享号 > 粘性；贡献者自有账号优先（prioritizeOwnKeys 在之后调用）。
package app

// prioritizeSharedKeys 把共享号稳定提到队首（两组内部顺序不变，保留洗牌随机性）；
// 无共享号或全是共享号时原样返回同一个切片。
func prioritizeSharedKeys(keys []map[string]any) []map[string]any {
	if len(keys) < 2 {
		return keys
	}
	nShared := 0
	for _, k := range keys {
		if intOf(k, "shared") == 1 {
			nShared++
		}
	}
	// 全是共享号或没有共享号：次序不变，直接返回原切片
	if nShared == 0 || nShared == len(keys) {
		return keys
	}
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		if intOf(k, "shared") == 1 {
			out = append(out, k)
		}
	}
	for _, k := range keys {
		if intOf(k, "shared") != 1 {
			out = append(out, k)
		}
	}
	return out
}

// deferSessionLockToShared 本轮是否应放弃粘性锁定、按共享号优先随机选号
//
// 条件：有绑定账号（boundKeyID > 0）且候选里存在共享号。
// 绑定的是普通号 → 改试共享号；绑定的是共享号 → 也不锁定，重新随机挑共享号
// （共享号是先用先弃的临时号，不能死磕一个）。
func deferSessionLockToShared(keys []map[string]any, boundKeyID int) bool {
	return boundKeyID > 0 && hasSharedKey(keys)
}

// hasSharedKey 候选里是否有共享号
func hasSharedKey(keys []map[string]any) bool {
	for _, k := range keys {
		if intOf(k, "shared") == 1 {
			return true
		}
	}
	return false
}
