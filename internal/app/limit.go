// 每日请求数限流（对齐 PHP common/limit.php）。
//
// 三级缓存读法：L1 进程内 5s → Redis 5s → DB 为准。
// 写侧用 Redis Lua 做原子 INCR+EXPIRE，避免并发下「计数丢失/永不过期」。
//
// 关联：levels.go（档位）、billing.go（扣费）、app.go（缓存失效）。
package app

import (
	"strings"
	"time"
)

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
//
// 写库后必须让读缓存失效（2026-11-23 修复「日限额可被绕过」）：
//
//	ClientUsedToday 把结果缓存在 L1(5s) 与 Redis(5s)，而本函数只写 DB。
//	不失效缓存时，同一个 5 秒窗口内：
//	  请求1 → 检查（缓存0 或 DB0）通过 → 计数入库=1
//	  请求2 → 读缓存（仍是 0）通过 → 计数入库=2
//	  请求3 → 读缓存（仍是 0）通过 → 计数入库=3  ← 已超 daily_limit=2
//	实测：daily_limit=2 的密钥连发 4 次全部 200，等 5 秒缓存过期后
//	第 5 次才被 429 拦下。日限额形同虚设。
//
// 失效而非回写：回写可能写出旧值（并发下另一请求刚加过），删掉让下次读
// 重新走 DB 取准确值。L1 与 Redis 两层都要清，只清一层仍会读到另一层旧值。
func (a *App) RateHit(ckey, period string) {
	a.DB.Exec(
		"INSERT INTO rate_counters (ckey, period, count) VALUES (?, ?, 1) ON DUPLICATE KEY UPDATE count = count + 1",
		ckey, period)
	// 让该计数对应的读缓存失效。ckey 形如 "client:<id>"，缓存键是 "daily:<id>"。
	// 非 client: 前缀的 ckey（如 source:）没有 daily 缓存，跳过。
	if id, ok := strings.CutPrefix(ckey, "client:"); ok {
		cacheKey := "daily:" + id
		a.l1.del(cacheKey)
		a.Redis.Del(cacheKey)
	}
}

// PurgeOldRateCounters 清理过期限流计数（保留近 30 天）
//
// 为什么需要：rate_counters 以 (ckey, period) 为主键，每个「密钥 × 时段」
// 一行，只增不减。不清理的话，日限额计数会随时间无限累积。
//
// 为什么由调度器调用而不是挂在仪表盘接口里：它原本写在 adminDashboard 的
// 读路径上——「打开后台首页」会顺带执行一次 DELETE，属于读接口产生写副作用，
// 既是意外行为（管理员看统计不该改库），也让清理频率取决于「有没有人打开后台」。
// 移到调度器后语义清晰：每分钟检查一次，与其它后台维护任务同源。
func (a *App) PurgeOldRateCounters(keepDays int) int {
	if keepDays <= 0 {
		keepDays = 30
	}
	cutoff := a.Now().AddDate(0, 0, -keepDays).Format("2006-01-02 15:04")
	n, _, err := a.DB.Exec("DELETE FROM rate_counters WHERE period < ?", cutoff)
	if err != nil {
		return 0
	}
	return int(n)
}
