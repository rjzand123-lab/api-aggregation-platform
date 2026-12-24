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
// 详细决策记录已移入知识库与提交说明。
func (a *App) sourceCooldownHits(sourceID int, inc bool, ttlSeconds int) int {
	key := "source_cd_hits:" + Itoa(sourceID)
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
	key := "source_cd:" + Itoa(sourceID)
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
		a.Redis.SetEX(key, int(ttl), Itoa(int(until)))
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
	t, err := time.ParseInLocation("2006-01-02 15:04:05", s, a.locOrUTC())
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

// ---- 合并自 cooldown_part2.go ----

// 本文件由 cooldown.go 按职责拆分而来（原文件超 200 行硬上限）。

// SourceCooldownMark 标记源冷却
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
const KeyCooldownSeconds = 60

// keyCdSecondsToNextMinute 兼容旧调用点的兜底秒数（现在恒为 60）
func keyCdSecondsToNextMinute() int {
	return KeyCooldownSeconds
}

// KeyCooldownActive 该密钥是否在限流冷却中
// 详细决策记录已移入知识库与提交说明。
func (a *App) KeyCooldownActive(keyID int) bool {
	if !a.RouteCooldownEnabled() || keyID <= 0 {
		return false
	}
	// Redis 未接（单测 / 安装向导 / 缓存故障）：按「未冷却」处理。
	// 详细决策记录已移入知识库与提交说明。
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

// ---- 合并自 cooldown_part3.go ----

// 本文件由 cooldown.go 按职责拆分而来（原文件超 200 行硬上限）。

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
	if keyID <= 0 || !a.RouteCooldownEnabled() {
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
	a.Redis.SetEX("kcd:"+Itoa(keyID), sec, "1")
	return sec
}

// KeyCooldownClear 成功一次即解除该密钥冷却
func (a *App) KeyCooldownClear(keyID int) {
	if keyID <= 0 {
		return
	}
	a.Redis.Del("kcd:" + Itoa(keyID))
}

// CooldownWait 冷却期等待查询
//
// 详细决策记录已移入知识库与提交说明。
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
		if model != "" && !a.sourceSupportsModel(src, model) {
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
		return "模型服务暂时达到上游限流，约 " + Itoa(retry) + " 秒后自动恢复",
			429, retry
	}
	return "模型服务暂时不可用（" + reason + "），约 " + Itoa(retry) + " 秒后自动重试",
		503, retry
}

// ---- 合并自 cooldown_part4.go ----

// 本文件由 cooldown.go 按职责拆分而来（原文件超 200 行硬上限）。

// KeyCooldownWaitScan 扫描候选源的 key 级冷却，返回最早恢复秒数
//
// 用于选源完全失败时判断「是不是所有源的密钥都在冷却」。
func (a *App) KeyCooldownWaitScan(model string, keyType *int, userID *int, tierMask *int) int {
	best := 0
	for _, src := range a.SourcesForUser(userID) {
		if !a.SourceRouteAllowed(keyType, src, userID, tierMask) {
			continue
		}
		if model != "" && !a.sourceSupportsModel(src, model) {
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
