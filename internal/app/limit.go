// 每日请求数限流（对齐 PHP common/limit.php）。
//
// 三级缓存读法：L1 进程内 5s → Redis 5s → DB 为准。
// 写侧用 Redis Lua 做原子 INCR+EXPIRE，避免并发下「计数丢失/永不过期」。
//
// 关联：levels.go（档位）、billing.go（扣费）、app.go（缓存失效）。
package app

import "time"

// ClientUsedToday 某客户端当天请求数（L1 5s → Redis 5s → DB）
func (a *App) ClientUsedToday(clientID int) int {
	cacheKey := "daily:" + itoa(clientID)
	if v, ok := a.l1.get(cacheKey); ok {
		if n, ok := v.(int); ok {
			return n
		}
	}
	if cached, err := a.Redis.Get(cacheKey); err == nil && cached != "" {
		n := atoiSafe(cached)
		a.l1.set(cacheKey, n, 5*time.Second)
		return n
	}
	period := a.Now().Format("2006-01-02")
	count := 0
	if row, err := a.DB.QueryRow(
		"SELECT count FROM rate_counters WHERE ckey = ? AND period = ?",
		"client:"+itoa(clientID), period); err == nil {
		count = intOf(row, "count")
	}
	a.Redis.SetEX(cacheKey, 5, itoa(count))
	a.l1.set(cacheKey, count, 5*time.Second)
	return count
}

// RateHit 窗口计数 +1（UPSERT，不返回累计值）
func (a *App) RateHit(ckey, period string) {
	a.DB.Exec(
		"INSERT INTO rate_counters (ckey, period, count) VALUES (?, ?, 1) ON DUPLICATE KEY UPDATE count = count + 1",
		ckey, period)
}
