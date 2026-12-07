// 源级冷却与密钥级冷却（与 PHP common/source-cooldown.php、common/key-cooldown.php 对齐）。
//
// 源级冷却把「这一轮撞坏的源」记住一段时间，到期自动复活，避免下一轮请求又优先撞同一个坏源。
// 密钥级冷却粒度更细：单个 Key 撞 429 后在分钟窗口内跳过它，其它 Key 仍可服务。
package app

import (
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