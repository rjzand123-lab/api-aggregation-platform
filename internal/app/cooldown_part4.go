// 本文件由 cooldown.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

// KeyCooldownWaitScan 扫描候选源的 key 级冷却，返回最早恢复秒数
//
// 用于选源完全失败时判断「是不是所有源的密钥都在冷却」。
func (a *App) KeyCooldownWaitScan(model string, keyType *int, userID *int, tierMask *int) int {
	best := 0
	for _, src := range a.SourcesForUser(userID) {
		if !a.SourceRouteAllowed(keyType, src, userID, tierMask) {
			continue
		}
		if model != "" && !SourceSupports(src, model) {
			continue
		}
		if a.SourceCooldownActive(intOf(src, "id")) {
			continue // 源级冷却由 CooldownWaitScan 负责
		}
		keys := a.SourceKeysEnabled(intOf(src, "id"))
		if len(keys) == 0 {
			continue
		}
		ids := make([]int, 0, len(keys))
		for _, k := range keys {
			ids = append(ids, intOf(k, "id"))
		}
		rem := a.KeyCooldownMinRemaining(ids)
		if rem <= 0 {
			return 0 // 至少有一个 key 可用
		}
		if best == 0 || rem < best {
			best = rem
		}
	}
	return best
}
