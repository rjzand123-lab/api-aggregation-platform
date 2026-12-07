// 本文件由 cooldown.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"time"
)

// SourceCooldownMark 标记源冷却
//
// reason: 限流 / 凭据失效 / 上游故障（只作展示与审计）
//
// 总开关 route_cooldown_enabled=0 时直接返回、不写库（2026-11-29 修复）：
// 判定侧（SourceCooldownActive）早就受开关控制，但标记侧不受控，
// 于是「关掉开关排查问题」期间冷却仍被写进 api_sources.cooldown_until
// 与 Redis —— 管理员把开关重新打开的那一刻，这些冷却立刻全部复活，
// 看起来像「开关没生效」。开关关闭 = 整个冷却机制停摆，读写两侧必须一致。
func (a *App) SourceCooldownMark(sourceID int, seconds int, reason string) {
	if !a.RouteCooldownEnabled() || sourceID <= 0 {
		return
	}
	until := time.Now().Add(time.Duration(seconds) * time.Second)
	untilStr := until.In(a.locOrUTC()).Format("2006-01-02 15:04:05")
	a.DB.Exec("UPDATE api_sources SET cooldown_until = ?, cooldown_reason = ? WHERE id = ?",
		untilStr, reason, sourceID)
	// 覆盖 Redis 键，跨进程即时生效
	a.Redis.SetEX("source_cd:"+Itoa(sourceID), seconds, Itoa(int(until.Unix())))
	a.l1.set("source_cd:"+Itoa(sourceID), until.Unix(), sourceCooldownCacheTTL*time.Second)
	a.l1.del("sources_enabled")
}

// SourceCooldownClear 成功一次即清除冷却（同时归零连续失败计数）
func (a *App) SourceCooldownClear(sourceID int) {
	if sourceID <= 0 {
		return
	}
	a.DB.Exec("UPDATE api_sources SET cooldown_until = NULL, cooldown_reason = '' WHERE id = ?", sourceID)
	a.Redis.Del("source_cd:"+Itoa(sourceID), "source_cd_hits:"+Itoa(sourceID))
	a.l1.del("source_cd:" + Itoa(sourceID))
	a.l1.del("sources_enabled")
}

// ---------------------------------------------------------------- 源级分钟限流

// SourceRateLimited 源是否**已经**超过每分钟请求限制（纯只读判断）
//
// 重要：本函数只读，绝不计数。
//
// 历史缺陷（2026-11-22 修复）：本函数曾是「INCR 后返回是否超限」，
// 而它的唯一调用点在 selector.SourceCandidates 的**候选源循环内部**——
// 于是「一次用户请求」会对该请求能看到的**每一个源**都 +1。
// 后果是灾难性的：
//
//	别名 deepseek-flash 后面挂 5 个源兜底，用户请求 1 次 → 5 个源各 +1；
//	60 次请求后 → 5 个源全部到 61，同时越过 60/分钟上限；
//	第 61 次请求 SourceCandidates 返回空 → 503「没有可用的 API 源」。
//
// 也就是「查询状态」被当成「消耗配额」，兜底源越多、耗尽得越快，
// 本该靠 failover 分摊的设计反而被这一行代码抵消掉。
//
// 现在：判断只读；计数由 RateHitSource 在**真正向上游发请求前**显式调用。
func (a *App) SourceRateLimited(sourceID int, model string) bool {
	limit := a.Cfg.Limits.SourceMinute
	if limit <= 0 {
		limit = 60
	}
	redisKey := "rate:source:" + Itoa(sourceID)
	if a.Redis != nil {
		if v, err := a.Redis.Get(redisKey); err == nil {
			if v == "" {
				return false // 无计数 = 本分钟还没请求过
			}
			return atoiSafe(v) >= limit
		}
	}
	// Redis 不可用：降级查库（同样只读）
	period := a.Now().Format("2006-01-02 15:04")
	ckey := "source:" + Itoa(sourceID)
	count := 0
	if row, err := a.DB.QueryRow(
		"SELECT count FROM rate_counters WHERE ckey = ? AND period = ?",
		ckey, period); err == nil {
		count = intOf(row, "count")
	}
	return count >= limit
}

// RateHitSource 记录「本源即将处理一次请求」（真正发往上游前调用）
//
// 与 SourceRateLimited 分离是本次修复的核心：只有真打上游才消耗配额。
// 选源阶段遍历候选时不得调用本函数，否则又会退化成「查一次算一次」。
func (a *App) RateHitSource(sourceID int) {
	redisKey := "rate:source:" + Itoa(sourceID)
	// 原子 INCR + EXPIRE：分开写会在两步之间产生 TTL=-1 的僵死键，
	// 计数超过上限后该源永久不可用（线上实测 count=128/TTL=-1）。
	if _, err := a.Redis.IncrWithTTL(redisKey, 60); err == nil {
		return
	}
	// 降级：DB 计数（原子 UPSERT）
	period := a.Now().Format("2006-01-02 15:04")
	ckey := "source:" + Itoa(sourceID)
	a.DB.Exec(
		`INSERT INTO rate_counters (ckey, period, count) VALUES (?, ?, 1)
		 ON DUPLICATE KEY UPDATE count = count + 1`, ckey, period)
}

// ---------------------------------------------------------------- 密钥级冷却

// toInt64Any 任意数值形态 → int64
func toInt64Any(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case int:
		return int64(x), true
	case float64:
		return int64(x), true
	case string:
		return int64(atoiSafe(x)), true
	case []byte:
		return int64(atoiSafe(string(x))), true
	}
	return 0, false
}

// KeyCooldownSeconds 密钥撞限流后的冷却时长（秒）
//
// 2026-11-23 按需求改为**固定 60 秒**：上游（魔塔社区等）的限流窗口就是
// 「这一分钟内不许再打」，而旧实现按「到下一个整分钟」计算（5..60 秒），
// 会在 12:00:59 撞限流时只冷却 1 秒——几乎立刻又被选中，等于没冷却。
// 固定 60 秒保证「这次撞限流 → 接下来 60 秒内直接越过该密钥」。
const KeyCooldownSeconds = 60

// keyCdSecondsToNextMinute 兼容旧调用点的兜底秒数（现在恒为 60）
func keyCdSecondsToNextMinute() int {
	return KeyCooldownSeconds
}

// KeyCooldownActive 该密钥是否在限流冷却中
//
// 受总开关 route_cooldown_enabled 控制（2026-11-29 修复）：此前只有源级
// SourceCooldownActive 看开关，密钥级与额度级冷却照旧拦请求 —— 管理员
// 关掉开关排查故障时，实际仍被这两种冷却挡住，开关只关了一半。
//
// 注意：KeyCooldownRemaining / QuotaCooldownRemaining 是「还剩多久」的
// 展示查询，**不加**开关判断 —— 后台该显示真实剩余时间，开关只管「是否拦」。
func (a *App) KeyCooldownActive(keyID int) bool {
	if !a.RouteCooldownEnabled() || keyID <= 0 {
		return false
	}
	// Redis 未接（单测 / 安装向导 / 缓存故障）：按「未冷却」处理。
	//
	// 2026-12-01 修复：此前没有这层守卫，nil Pool 会直接解引用 panic。
	// 生产上 Redis 一挂就会把每个请求打成 500，而冷却本身只是优化项——
	// 判不出来就该放行，不能反过来让整站不可用（与 KeyLeaseAcquire
	// 里「Redis 不可用时放行」同一口径）。
	if a.Redis == nil {
		return false
	}
	// EXISTS 语义：TTL >= 0 表示存在
	ttl, err := a.Redis.TTL("kcd:" + Itoa(keyID))
	if err != nil {
		return false
	}
	return ttl != -2
}

// KeyCooldownRemaining 该密钥还要冷却多少秒（0=未在冷却）
func (a *App) KeyCooldownRemaining(keyID int) int {
	if keyID <= 0 || a.Redis == nil {
		return 0
	}
	ttl, err := a.Redis.TTL("kcd:" + Itoa(keyID))
	if err != nil || ttl <= 0 {
		return 0
	}
	return int(ttl)
}