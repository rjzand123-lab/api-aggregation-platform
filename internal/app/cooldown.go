// 源级冷却与密钥级冷却（与 PHP common/source-cooldown.php、common/key-cooldown.php 对齐）。
//
// 源级冷却把「这一轮撞坏的源」记住一段时间，到期自动复活，避免下一轮请求又优先撞同一个坏源。
// 密钥级冷却粒度更细：单个 Key 撞 429 后在分钟窗口内跳过它，其它 Key 仍可服务。
package app

import (
	"strings"
	"time"
)

// 退避阶梯：第 1/2/3+ 次失败分别冷却 60/300/900 秒
var sourceCooldownBackoff = []int{60, 300, 900}

const (
	// 401/403 凭据失效冷却：比限流更久，留给管理员换 Key
	sourceCooldownAuthSeconds = 1800
	// Retry-After 上限，防止上游返回离谱值把源封一天
	sourceCooldownMaxSeconds = 3600
	// 负缓存 TTL：源正常时也缓存 0，避免每个候选都查库
	sourceCooldownCacheTTL = 5
)

// RouteCooldownEnabled 冷却总开关（settings.route_cooldown_enabled，默认开）
func (a *App) RouteCooldownEnabled() bool {
	return a.SettingGet("route_cooldown_enabled", "1") == "1"
}

// sourceCooldownHits Redis 里的连续失败计数；inc=true 时自增并续期 1h
func (a *App) sourceCooldownHits(sourceID int, inc bool) int {
	key := "source_cd_hits:" + itoa(sourceID)
	if !inc {
		v, err := a.Redis.Get(key)
		if err != nil {
			return 0
		}
		return atoiSafe(v)
	}
	// 原子 INCR + EXPIRE（同 SourceRateLimited 的修复）：
	// 两步之间中断会留下 TTL=-1 的永久键，导致冷却命中次数永久累积，
	// 该源每次失败都按最高档（900 秒）冷却，等于近乎永久不可用。
	n, err := a.Redis.IncrWithTTL(key, 3600)
	if err != nil {
		return 0
	}
	return int(n)
}

// SourceCooldownSeconds 计算本次冷却秒数：Retry-After 优先，否则按连续失败次数走退避阶梯
func (a *App) SourceCooldownSeconds(sourceID int, retryAfter int) int {
	if retryAfter > 0 {
		if retryAfter > sourceCooldownMaxSeconds {
			return sourceCooldownMaxSeconds
		}
		if retryAfter < 1 {
			return 1
		}
		return retryAfter
	}
	hits := a.sourceCooldownHits(sourceID, true)
	if hits < 1 {
		hits = 1
	}
	idx := hits
	if idx > len(sourceCooldownBackoff) {
		idx = len(sourceCooldownBackoff)
	}
	return sourceCooldownBackoff[idx-1]
}

// SourceCooldownActive 源是否在冷却中
func (a *App) SourceCooldownActive(sourceID int) bool {
	if !a.RouteCooldownEnabled() || sourceID <= 0 {
		return false
	}
	key := "source_cd:" + itoa(sourceID)
	now := time.Now().Unix()

	if v, ok := a.l1.get(key); ok {
		// 缓存值可能是 int64 / int / string（跨类型往返），统一按数值比较
		if n, ok := toInt64Any(v); ok {
			return n > now
		}
	}
	var until int64
	cached, err := a.Redis.Get(key)
	if err == nil && cached != "" {
		until = int64(atoiSafe(cached))
	} else {
		until = a.sourceCooldownFromDB(sourceID)
		ttl := int64(sourceCooldownCacheTTL)
		if until > now && until-now < int64(sourceCooldownMaxSeconds) {
			ttl = until - now
		}
		if ttl < 1 {
			ttl = 1
		}
		a.Redis.SetEX(key, int(ttl), itoa(int(until)))
	}
	a.l1.set(key, until, sourceCooldownCacheTTL*time.Second)
	return until > now
}

// sourceCooldownFromDB 从库读冷却到期时间戳；无冷却/读失败返回 0
func (a *App) sourceCooldownFromDB(sourceID int) int64 {
	row, err := a.DB.QueryRow("SELECT cooldown_until FROM api_sources WHERE id = ? LIMIT 1", sourceID)
	if err != nil {
		return 0
	}
	s := strOf(row, "cooldown_until")
	if s == "" {
		return 0
	}
	t, err := time.ParseInLocation("2006-01-02 15:04:05", s, a.loc)
	if err != nil {
		return 0
	}
	return t.Unix()
}

// SourceCooldownRemaining 源还要冷却多少秒（0=不在冷却）
func (a *App) SourceCooldownRemaining(sourceID int) int {
	until := a.sourceCooldownFromDB(sourceID)
	if until <= 0 {
		return 0
	}
	rem := int(until - time.Now().Unix())
	if rem < 0 {
		return 0
	}
	return rem
}

// SourceCooldownMark 标记源冷却
//
// reason: 限流 / 凭据失效 / 上游故障（只作展示与审计）
func (a *App) SourceCooldownMark(sourceID int, seconds int, reason string) {
	if sourceID <= 0 {
		return
	}
	until := time.Now().Add(time.Duration(seconds) * time.Second)
	untilStr := until.In(a.loc).Format("2006-01-02 15:04:05")
	a.DB.Exec("UPDATE api_sources SET cooldown_until = ?, cooldown_reason = ? WHERE id = ?",
		untilStr, reason, sourceID)
	// 覆盖 Redis 键，跨进程即时生效
	a.Redis.SetEX("source_cd:"+itoa(sourceID), seconds, itoa(int(until.Unix())))
	a.l1.set("source_cd:"+itoa(sourceID), until.Unix(), sourceCooldownCacheTTL*time.Second)
	a.l1.del("sources_enabled")
}

// SourceCooldownClear 成功一次即清除冷却（同时归零连续失败计数）
func (a *App) SourceCooldownClear(sourceID int) {
	if sourceID <= 0 {
		return
	}
	a.DB.Exec("UPDATE api_sources SET cooldown_until = NULL, cooldown_reason = '' WHERE id = ?", sourceID)
	a.Redis.Del("source_cd:"+itoa(sourceID), "source_cd_hits:"+itoa(sourceID))
	a.l1.del("source_cd:" + itoa(sourceID))
	a.l1.del("sources_enabled")
}

// ---------------------------------------------------------------- 源级分钟限流

// SourceRateLimited 源是否超过每分钟请求限制
// 用 Redis INCR + 60s TTL，Redis 不可用时降级查库。
func (a *App) SourceRateLimited(sourceID int, model string) bool {
	limit := a.Cfg.Limits.SourceMinute
	if limit <= 0 {
		limit = 60
	}
	redisKey := "rate:source:" + itoa(sourceID)
	// 原子 INCR + EXPIRE：分开写会在两步之间产生 TTL=-1 的僵死键，
	// 计数超过上限后该源永久不可用（线上实测 count=128/TTL=-1）。
	n, err := a.Redis.IncrWithTTL(redisKey, 60)
	if err == nil {
		return int(n) > limit
	}
	// 降级：DB 计数（原子 UPSERT + 读回）
	//
	// 修复了一个两边都存在的缺陷：原实现只 SELECT 不 INSERT，而 rate_counters
	// 由 rate_hit/rate_get 写入——这两个函数在降级路径里从未被调用。
	// 结果是「Redis 不可用 = 限流完全失效」，所有压力直接传导到上游。
	// 这里改为 UPSERT 递增后读回，与 Redis 路径语义一致。
	period := a.Now().Format("2006-01-02 15:04")
	ckey := "source:" + itoa(sourceID)
	if _, _, err := a.DB.Exec(
		`INSERT INTO rate_counters (ckey, period, count) VALUES (?, ?, 1)
		 ON DUPLICATE KEY UPDATE count = count + 1`, ckey, period); err != nil {
		// DB 也不可用：保守放行（宁可漏限流，不要全部拒绝服务）
		return false
	}
	count := 0
	if row, err := a.DB.QueryRow(
		"SELECT count FROM rate_counters WHERE ckey = ? AND period = ?",
		ckey, period); err == nil {
		count = intOf(row, "count")
	}
	return count > limit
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

// keyCdSecondsToNextMinute 距下一分钟窗口的秒数，夹紧 5..60
func keyCdSecondsToNextMinute() int {
	s := 60 - int(time.Now().Unix()%60)
	if s < 5 {
		return 5
	}
	if s > 60 {
		return 60
	}
	return s
}

// KeyCooldownActive 该密钥是否在限流冷却中
func (a *App) KeyCooldownActive(keyID int) bool {
	if keyID <= 0 {
		return false
	}
	// EXISTS 语义：TTL >= 0 表示存在
	ttl, err := a.Redis.TTL("kcd:" + itoa(keyID))
	if err != nil {
		return false
	}
	return ttl != -2
}

// KeyCooldownRemaining 该密钥还要冷却多少秒（0=未在冷却）
func (a *App) KeyCooldownRemaining(keyID int) int {
	if keyID <= 0 {
		return 0
	}
	ttl, err := a.Redis.TTL("kcd:" + itoa(keyID))
	if err != nil || ttl <= 0 {
		return 0
	}
	return int(ttl)
}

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

// KeyCooldownMark 标记密钥冷却（默认到下一分钟），返回本次冷却秒数
func (a *App) KeyCooldownMark(keyID int, seconds *int) int {
	if keyID <= 0 {
		return 0
	}
	sec := keyCdSecondsToNextMinute()
	if seconds != nil {
		sec = *seconds
		if sec < 1 {
			sec = 1
		}
		if sec > 60 {
			sec = 60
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
