// 本文件由 cooldown.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strings"
	"time"
)

// KeyCooldownMinRemaining 一组密钥里最早恢复的还要等几秒（0=至少一个可用）
func (a *App) KeyCooldownMinRemaining(keyIDs []int) int {
	min := -1
	for _, id := range keyIDs {
		rem := a.KeyCooldownRemaining(id)
		if rem <= 0 {
			return 0
		}
		if min < 0 || rem < min {
			min = rem
		}
	}
	if min < 0 {
		return 0
	}
	return min
}

// KeyCooldownMark 标记密钥冷却（默认 60 秒），返回本次冷却秒数
//
// 上限放宽到 24 小时：每日额度耗尽（QuotaExhausted）要冷却到「次日刷新时刻」，
// 那可能远大于 60 秒。限流路径仍只传 nil（= KeyCooldownSeconds）。
func (a *App) KeyCooldownMark(keyID int, seconds *int) int {
	if keyID <= 0 {
		return 0
	}
	sec := KeyCooldownSeconds
	if seconds != nil {
		sec = *seconds
		if sec < 1 {
			sec = 1
		}
		if sec > 86400 {
			sec = 86400
		}
	}
	a.Redis.SetEX("kcd:"+itoa(keyID), sec, "1")
	return sec
}

// KeyCooldownClear 成功一次即解除该密钥冷却
func (a *App) KeyCooldownClear(keyID int) {
	if keyID <= 0 {
		return
	}
	a.Redis.Del("kcd:" + itoa(keyID))
}

// KeyCooldownExists 用 EXISTS 精确判断（用于与 PHP 的 (bool)$r->exists 对齐的场景）
func (a *App) KeyCooldownExists(keyID int) bool {
	return a.KeyCooldownActive(keyID)
}

// CooldownWait 冷却期等待查询
//
// 背景：源级冷却会把限流/故障的源暂时移出候选集，选源随即失败，
// 旧行为一律报 503「没有可用的 API 源」，客户端看不出是限流、也不会退避重试。
// 这里只读：按与选源相同的过滤口径扫描候选，取仍在冷却中的最长剩余秒数与原因，
// 让选源失败时能给出准确状态码（限流=429 + Retry-After）而不是笼统的 503。
type CooldownWait struct {
	Seconds int
	Reason  string
}

// CooldownWaitScan 扫描候选源，返回仍在冷却中的最长剩余秒数
//
// model 为空表示 auto 模式（不按模型过滤）。
func (a *App) CooldownWaitScan(model string, keyType *int, userID *int, tierMask *int, requireVision bool) CooldownWait {
	best := CooldownWait{}
	if !a.RouteCooldownEnabled() {
		return best
	}
	now := time.Now()
	for _, src := range a.SourcesForUser(userID) {
		if !a.SourceRouteAllowed(keyType, src, userID, tierMask) {
			continue
		}
		if model != "" && !SourceSupports(src, model) {
			continue
		}
		if requireVision && !SourceHasVision(src) {
			continue
		}
		until := a.sourceCooldownFromDB(intOf(src, "id"))
		if until <= now.Unix() {
			continue
		}
		rem := int(until - now.Unix())
		if rem > best.Seconds {
			best.Seconds = rem
			best.Reason = strOf(src, "cooldown_reason")
		}
	}
	return best
}

// CooldownReject 选源失败时的准确拒绝（429 限流 / 503 其它）
//
// 返回 (消息, 状态码, Retry-After)；无冷却返回零值。
func (a *App) CooldownReject(wait CooldownWait) (string, int, int) {
	if wait.Seconds <= 0 {
		return "", 0, 0
	}
	reason := wait.Reason
	isRateLimit := reason == "" || strings.Contains(reason, "限流")
	retry := wait.Seconds
	if retry < 1 {
		retry = 1
	}
	if isRateLimit {
		return "模型服务暂时达到上游限流，约 " + itoa(retry) + " 秒后自动恢复",
			429, retry
	}
	return "模型服务暂时不可用（" + reason + "），约 " + itoa(retry) + " 秒后自动重试",
		503, retry
}

// KeyCooldownWaitFor 选中源的密钥全部在冷却时，返回最早恢复的剩余秒数
//
// 场景：源级没冷却，但该源所有密钥都在 key 级冷却中（并发打满 RPM 后常见）。
// 此时选源会因 SourceKeysEnabled 有 key 但全在冷却而失败，
// 应给出 429 + Retry-After 而不是笼统的 503。
func (a *App) KeyCooldownWaitFor(src map[string]any) int {
	keys := a.SourceKeysEnabled(intOf(src, "id"))
	if len(keys) == 0 {
		return 0
	}
	ids := make([]int, 0, len(keys))
	for _, k := range keys {
		ids = append(ids, intOf(k, "id"))
	}
	return a.KeyCooldownMinRemaining(ids)
}
