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
//
// 阶梯只在「同一个源短时间内连续 5xx」时才有意义。计数键的生命周期必须与
// 本次冷却时长严格对齐（见 sourceCooldownHits / SourceCooldownSeconds）：
// 冷却一到期，计数随即归零，下次失败重新从 60 秒起步。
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

// sourceCooldownHits Redis 里的连续失败计数；inc=true 时自增
//
// ttlSeconds 是本次冷却时长：计数键的 TTL **必须等于本次冷却秒数**，
// 这样「冷却结束」与「计数归零」是同一个时刻。
//
// 历史缺陷（2026-11-23 修复）：旧实现固定用 IncrWithTTL(key, 3600)，
// 即计数键活 1 小时而冷却只有 60/300/900 秒。后果是自我强化的死循环：
//
//	第 1 次 5xx → 冷却 60s，hits=1
//	60s 后冷却到期，但 hits 仍为 1（还差 1 小时才过期）
//	第 2 次 5xx → hits=2 → 冷却 300s
//	300s 后到期，hits 仍是 2 → 第 3 次 5xx 直接 900s
//	此后每次失败都按最高档锁 15 分钟
//
// 更糟的是 SourceCooldownClear（唯一会删这个键的地方）只在**成功返回**时调用，
// 而源在 900 秒冷却期里根本不会被选中 → 永远不可能成功 → 计数永远清不掉。
// 实测线上 `aiapi:source_cd_hits:75 = 4` 而该源 `fail_count = 1`，
// 计数与实际失败次数脱钩，坐实了这个累积。
//
// 修复：TTL 与本次冷却时长一致。冷却到期 = 计数归零，阶梯重新从 60 秒开始。
// ttlSeconds <= 0 时按最高档兜底，避免写出 TTL=-1 的永久键。
func (a *App) sourceCooldownHits(sourceID int, inc bool, ttlSeconds int) int {
	key := "source_cd_hits:" + itoa(sourceID)
	if !inc {
		v, err := a.Redis.Get(key)
		if err != nil {
			return 0
		}
		return atoiSafe(v)
	}
	if ttlSeconds <= 0 {
		ttlSeconds = sourceCooldownBackoff[len(sourceCooldownBackoff)-1]
	}
	// 原子 INCR + EXPIRE，且**每次都重置 TTL**：
	// 必须用 IncrWithTTLReset 而不是 IncrWithTTL —— 后者只在首次 INCR 时设 TTL，
	// 第二次失败时 TTL 仍是上一档的 60 秒（比 300 秒冷却短），
	// 于是冷却还没结束计数就先过期，或被拉到与冷却不一致的长度，
	// 两者都会破坏「冷却到期 == 计数归零」这个不变量。
	n, err := a.Redis.IncrWithTTLReset(key, ttlSeconds)
	if err != nil {
		return 0
	}
	return int(n)
}

// SourceCooldownSeconds 计算本次冷却秒数：Retry-After 优先，否则按连续失败次数走退避阶梯
//
// 计数与 TTL 必须基于**同一档位**，所以这里先读当前 hits 定档位算出秒数，
// 再把计数键的 TTL 设成这个秒数（见 sourceCooldownHits）。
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
	// 先读当前档位（不自增），据此得到本次冷却秒数
	hits := a.sourceCooldownHits(sourceID, false, 0) + 1
	if hits < 1 {
		hits = 1
	}
	idx := hits
	if idx > len(sourceCooldownBackoff) {
		idx = len(sourceCooldownBackoff)
	}
	sec := sourceCooldownBackoff[idx-1]
	// 自增并把 TTL 对齐到本次冷却时长：冷却结束 == 计数归零
	a.sourceCooldownHits(sourceID, true, sec)
	return sec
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
	redisKey := "rate:source:" + itoa(sourceID)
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
	ckey := "source:" + itoa(sourceID)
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
	redisKey := "rate:source:" + itoa(sourceID)
	// 原子 INCR + EXPIRE：分开写会在两步之间产生 TTL=-1 的僵死键，
	// 计数超过上限后该源永久不可用（线上实测 count=128/TTL=-1）。
	if _, err := a.Redis.IncrWithTTL(redisKey, 60); err == nil {
		return
	}
	// 降级：DB 计数（原子 UPSERT）
	period := a.Now().Format("2006-01-02 15:04")
	ckey := "source:" + itoa(sourceID)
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
