// 本文件由 quota.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"time"
)

// QuotaResetHour 该源每日额度的刷新整点（0-23，默认 0 = 零点）
func QuotaResetHour(src map[string]any) int {
	h := intOf(src, "quota_reset_hour")
	if h < 0 || h > 23 {
		return 0
	}
	return h
}

// QuotaResetAt 下一次额度刷新的时间点（站内时区）
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) QuotaResetAt(src map[string]any) time.Time {
	return a.QuotaResetAtFrom(src, a.Now())
}

// QuotaResetAtFrom 「以给定时刻为基准」的下一次刷新点
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) QuotaResetAtFrom(src map[string]any, now time.Time) time.Time {
	if a.loc != nil {
		now = now.In(a.loc)
	}
	h := QuotaResetHour(src)
	next := time.Date(now.Year(), now.Month(), now.Day(), h, 0, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

// QuotaCooldownSeconds 额度耗尽时该密钥还要冷却多少秒（至少 1 秒）
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) QuotaCooldownSeconds(src map[string]any) int {
	if a.QuotaCooldownUsesReset(src) {
		sec := int(a.QuotaResetAt(src).Sub(a.Now()).Seconds())
		if sec < 1 {
			sec = 1
		}
		if sec > 86400 {
			sec = 86400
		}
		return sec
	}
	sec := a.QuotaCooldownSec(src)
	if sec > 86400 {
		sec = 86400
	}
	return sec
}

// QuotaCooldownMark 把某密钥标记为「额度耗尽冷却」（到刷新时刻为止）
//
// 返回本次冷却秒数。同时写 Redis（热路径）与 api_sources 留痕（后台展示）。
func (a *App) QuotaCooldownMark(src map[string]any, keyID int) int {
	// 2026-12-19 审查修复：总开关关闭时不再写冷却（否则关开关仍累积、重开后复活）
	if !a.RouteCooldownEnabled() {
		return 0
	}
	sec := a.QuotaCooldownSeconds(src)
	if keyID > 0 {
		a.Redis.SetEX("qcd:"+Itoa(keyID), sec, "1")
		// 同步记录建立时刻：quotaCooldownForAccount 要靠它判断「缓存积分
		// 是不是冷却之后刷新的」，否则过期缓存会立刻把这条冷却清掉
		// （见 quota_cooldown_stamp.go）。
		a.QuotaCooldownMarkStamp(keyID, sec)
	}
	// 源级留痕：额度耗尽通常意味着**这个源今天都没额度了**（同一账号池），
	// 写库是为了后台「渠道列表」能直接看出状态；不影响转发判定。
	// 详细决策记录已移入知识库与提交说明。
	if sid := intOf(src, "id"); sid > 0 && a.DB != nil {
		// 留痕必须与 Redis 的 TTL 用同一个口径，否则后台显示的到期时间
		// 与转发实际跳过的时长对不上（固定时长口径下不再等于刷新整点）。
		until := a.Now().Add(time.Duration(sec) * time.Second).Format("2006-01-02 15:04:05")
		a.DB.Exec("UPDATE api_sources SET quota_exhausted_until = ? WHERE id = ?", until, sid)
		a.l1.del("sources_enabled")
	}
	return sec
}

// LongRateLimitMark 把某密钥标记为「日级限流」长冷却
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) LongRateLimitMark(src map[string]any, keyID int, retryAfter int) int {
	if !a.RouteCooldownEnabled() {
		return 0
	}
	toReset := a.QuotaCooldownSeconds(src) // 到刷新时刻的秒数（上限 24h）
	sec := toReset
	if retryAfter > 0 && retryAfter < sec {
		sec = retryAfter
	}
	if sec < 1 {
		sec = 1
	}
	if sec > 86400 {
		sec = 86400
	}
	if keyID > 0 {
		a.Redis.SetEX("qcd:"+Itoa(keyID), sec, "1")
		// 与 QuotaCooldownMark 同一口径：日级限流写 qcd 也要留建立时刻
		a.QuotaCooldownMarkStamp(keyID, sec)
	}
	if sid := intOf(src, "id"); sid > 0 && a.DB != nil {
		until := a.Now().Add(time.Duration(sec) * time.Second).Format("2006-01-02 15:04:05")
		a.DB.Exec("UPDATE api_sources SET quota_exhausted_until = ? WHERE id = ?", until, sid)
		if a.l1 != nil {
			a.l1.del("sources_enabled")
		}
	}
	return sec
}

// QuotaCooldownActive 该密钥是否处于「额度耗尽」冷却
//
// 受总开关 route_cooldown_enabled 控制（2026-11-29 修复，与 KeyCooldownActive
// 同批）：关掉开关即不再用额度冷却拦请求。QuotaCooldownRemaining 是展示用的
// 剩余时长查询，不加开关判断（见 KeyCooldownActive 的说明）。
func (a *App) QuotaCooldownActive(keyID int) bool {
	if !a.RouteCooldownEnabled() || keyID <= 0 {
		return false
	}
	// 未接 Redis 时无冷却状态（单测 / 安装向导阶段）。
	// 2026-11-30 修复：改造前这里直接解引用 nil Pool 会 panic，
	// 而本函数在请求路径上（prepareKeyCandidates 逐个候选账号调用）。
	if a.Redis == nil {
		return false
	}
	ttl, err := a.Redis.TTL("qcd:" + Itoa(keyID))
	if err != nil {
		return false
	}
	return ttl != -2
}

// QuotaCooldownRemaining 该密钥额度冷却剩余秒数（0 = 不在冷却）
func (a *App) QuotaCooldownRemaining(keyID int) int {
	if keyID <= 0 || a.Redis == nil {
		return 0
	}
	ttl, err := a.Redis.TTL("qcd:" + Itoa(keyID))
	if err != nil || ttl <= 0 {
		return 0
	}
	return int(ttl)
}

// QuotaCooldownClear 成功一次即清除额度冷却
func (a *App) QuotaCooldownClear(keyID int) {
	if keyID <= 0 {
		return
	}
	a.Redis.Del("qcd:" + Itoa(keyID))
}
