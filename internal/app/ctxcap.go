// 上下文容量的自动学习：按「源 + 模型」记录实测能吃下多少字符。
//
// 只用真实请求结果：成功记发了多少、超限记发了多少，一夹即真实上限。
// 缓存带 TTL（默认 5 分钟，ctxcap_ttl_sec），Redis 共享见 contextcap_redis.go。
package app

import (
	"log"
	"sync"
	"time"
)

// ctxCapDefaultTTL 本地缓存默认 TTL（5 分钟），settings ctxcap_ttl_sec 可覆盖
const ctxCapDefaultTTL = 300

// ctxCapRedisDefaultTTL Redis 共享键默认 TTL（1 小时），settings ctxcap_redis_ttl_sec 可覆盖
const ctxCapRedisDefaultTTL = 3600

// ctxCapNow 时钟函数（单测可替换以验证 TTL 过期）
var ctxCapNow = time.Now

// ctxCapLocal 本地缓存的单项
type ctxCapLocalItem struct {
	rec CtxCapRecord
	exp time.Time
}

// ctxCapLocalCache 带 TTL 的进程内缓存：键 sourceID|model → 已学到的容量
//
// 请求路径上每次都要读，走库太慢；这类数据变化很少（只在成功/超限时写），
// 写入时同步更新本进程，其它进程的感知由 TTL + Redis 共享兜住。
type ctxCapLocalCache struct {
	mu   sync.RWMutex
	data map[string]ctxCapLocalItem
}

var ctxCapCache = &ctxCapLocalCache{data: map[string]ctxCapLocalItem{}}

// CtxCapRecord 一次实测结果（对外类型，与旧签名兼容）
type CtxCapRecord struct {
	// MaxOKChars 已确认成功过的最大字符数（下限：至少能吃这么多）
	MaxOKChars int
	// MinFailChars 已确认超限的最小字符数（上限：这么多接不住）
	MinFailChars int
}

// ctxCapKey 缓存键
func ctxCapKey(sourceID int, model string) string {
	return Itoa(sourceID) + "|" + model
}

// ctxCapTTL 本地缓存 TTL（秒），settings ctxcap_ttl_sec 可覆盖
func (a *App) ctxCapTTL() int {
	ttl := ctxCapDefaultTTL
	if a != nil {
		if n := a.SettingInt("ctxcap_ttl_sec", 0); n > 0 {
			ttl = n
		}
	}
	return ttl
}

// ctxCapGet 读本地缓存（过期自动丢弃）
func ctxCapCacheGet(key string) (CtxCapRecord, bool) {
	ctxCapCache.mu.RLock()
	it, ok := ctxCapCache.data[key]
	ctxCapCache.mu.RUnlock()
	if !ok {
		return CtxCapRecord{}, false
	}
	if ctxCapNow().After(it.exp) {
		ctxCapCache.mu.Lock()
		// 只有仍是同一项时才删，避免删掉刚被写入的新值
		if cur, ok := ctxCapCache.data[key]; ok && !ctxCapNow().Before(cur.exp) {
			delete(ctxCapCache.data, key)
		}
		ctxCapCache.mu.Unlock()
		return CtxCapRecord{}, false
	}
	return it.rec, true
}

// ctxCapSet 写本地缓存并设置 TTL
func ctxCapSet(key string, rec CtxCapRecord, ttl time.Duration) {
	if ttl <= 0 {
		ttl = time.Duration(ctxCapDefaultTTL) * time.Second
	}
	ctxCapCache.mu.Lock()
	ctxCapCache.data[key] = ctxCapLocalItem{rec: rec, exp: ctxCapNow().Add(ttl)}
	ctxCapCache.mu.Unlock()
}

// ctxCapDelete 删本地缓存
func ctxCapDelete(key string) {
	ctxCapCache.mu.Lock()
	delete(ctxCapCache.data, key)
	ctxCapCache.mu.Unlock()
}

// ctxCapClearLocal 清空本地缓存（单测用）
func ctxCapClearLocal() {
	ctxCapCache.mu.Lock()
	ctxCapCache.data = map[string]ctxCapLocalItem{}
	ctxCapCache.mu.Unlock()
}

// ctxCapMergeOK 纯函数：成功只上调 MaxOKChars，不下调
func ctxCapMergeOK(rec CtxCapRecord, chars int) CtxCapRecord {
	if chars > rec.MaxOKChars {
		rec.MaxOKChars = chars
	}
	return rec
}

// ctxCapMergeFail 纯函数：超限只下调 MinFailChars，不上调（0 视为未知）
func ctxCapMergeFail(rec CtxCapRecord, chars int) CtxCapRecord {
	if chars > 0 && (rec.MinFailChars == 0 || chars < rec.MinFailChars) {
		rec.MinFailChars = chars
	}
	return rec
}

// CtxCapLookup 读取某源某模型已学到的容量（无记录返回零值）
//
// 只读缓存 + 只读库，不在请求路径上写；查不到就按零值处理，
// 调用方据此判断「还没学到东西」并原样放行。
// 顺序：本地缓存 → Redis 共享 → DB。
func (a *App) CtxCapLookup(sourceID int, model string) CtxCapRecord {
	var out CtxCapRecord
	if sourceID <= 0 || model == "" {
		return out
	}
	key := ctxCapKey(sourceID, model)
	if rec, ok := ctxCapCacheGet(key); ok {
		return CtxCapRecord{MaxOKChars: rec.MaxOKChars, MinFailChars: rec.MinFailChars}
	}
	// Redis 共享（开关 ctxcap_redis 默认开；不可用回退本地+DB）
	if rec, ok := a.ctxCapRedisGet(sourceID, model); ok {
		ctxCapSet(key, rec, time.Duration(a.ctxCapTTL())*time.Second)
		return CtxCapRecord{MaxOKChars: rec.MaxOKChars, MinFailChars: rec.MinFailChars}
	}
	if a == nil || a.DB == nil {
		return out
	}
	row, err := a.DB.QueryRow(
		`SELECT max_ok_chars, min_fail_chars FROM model_meta
		  WHERE source_id = ? AND model_id = ? LIMIT 1`, sourceID, model)
	if err != nil || row == nil {
		return out
	}
	out.MaxOKChars = intOf(row, "max_ok_chars")
	out.MinFailChars = intOf(row, "min_fail_chars")
	ctxCapSet(key, CtxCapRecord{MaxOKChars: out.MaxOKChars, MinFailChars: out.MinFailChars},
		time.Duration(a.ctxCapTTL())*time.Second)
	return out
}

// CtxCapRecordOK 记一次成功：该请求发了 chars 个字符，上游接住了
//
// 只上调不下调：成功只能证明「至少能吃这么多」，更大的历史成功值仍然成立。
func (a *App) CtxCapRecordOK(sourceID int, model string, chars int) {
	a.ctxCapRecord(sourceID, model, chars, 0)
}

// CtxCapRecordFail 记一次超限：该请求发了 chars 个字符，上游没接住
//
// 只下调不上调：超限只能证明「这么多接不住」，更小的失败值仍然成立。
func (a *App) CtxCapRecordFail(sourceID int, model string, chars int) {
	a.ctxCapRecord(sourceID, model, 0, chars)
}

// ctxCapRecord 写入实测结果（okChars 与 failChars 二选一）
//
// 单条 SQL 完成「只在更优时更新」的判定，不做先读后写（并发会互相覆盖）。
// 写 DB 后同步本地缓存与 Redis（Redis 不可用不影响主流程）。
func (a *App) ctxCapRecord(sourceID int, model string, okChars, failChars int) {
	if sourceID <= 0 || model == "" {
		return
	}
	if okChars <= 0 && failChars <= 0 {
		return
	}
	key := ctxCapKey(sourceID, model)
	// 本地合并：只上调/只下调
	cur, _ := ctxCapCacheGet(key)
	if okChars > 0 {
		cur = ctxCapMergeOK(cur, okChars)
	}
	if failChars > 0 {
		cur = ctxCapMergeFail(cur, failChars)
	}
	ttl := time.Duration(a.ctxCapTTL()) * time.Second
	ctxCapSet(key, cur, ttl)

	if a.DB == nil {
		// DB 不可用时仍让本进程与 Redis 能看到本次结果
		a.ctxCapRedisSet(sourceID, model, cur)
		return
	}
	if _, _, err := a.DB.Exec(
		`INSERT INTO model_meta (source_id, model_id) VALUES (?, ?)
		  ON DUPLICATE KEY UPDATE model_id = model_id`, sourceID, model); err != nil {
		a.ctxCapRedisSet(sourceID, model, cur)
		return
	}
	if okChars > 0 {
		if _, _, err := a.DB.Exec(
			`UPDATE model_meta SET max_ok_chars = ?
			  WHERE source_id = ? AND model_id = ?
			    AND (max_ok_chars IS NULL OR max_ok_chars < ?)`,
			okChars, sourceID, model, okChars); err != nil {
			log.Printf("上下文容量记录(成功)失败：源%d 模型%s：%v", sourceID, model, err)
		}
	}
	if failChars > 0 {
		if _, _, err := a.DB.Exec(
			`UPDATE model_meta SET min_fail_chars = ?
			  WHERE source_id = ? AND model_id = ?
			    AND (min_fail_chars IS NULL OR min_fail_chars > ?)`,
			failChars, sourceID, model, failChars); err != nil {
			log.Printf("上下文容量记录(超限)失败：源%d 模型%s：%v", sourceID, model, err)
		}
	}
	a.ctxCapRedisSet(sourceID, model, cur)
}
