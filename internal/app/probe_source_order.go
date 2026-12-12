// 补探候选顺序的内存快照（每小时算一次，调度每轮只读它）。
// 顺序 = 最近 24h 调用量降序：每轮只探一个模型，流量大的源必须排前面。
// 不每轮查库：那个顺序来自 request_logs 的 24h 聚合，一分钟一次等于
// 给数据库挂个常驻 GROUP BY，而结果一小时才可能变。
package app

import (
	"sync"
	"time"
)

// probeOrderTTL 候选顺序快照的有效期
const probeOrderTTL = time.Hour

var probeOrderCache struct {
	mu    sync.Mutex
	at    time.Time
	rows  []map[string]any
	valid bool
}

// probeSourceOrder 取补探候选顺序（内存快照，过期才回源）
func (a *App) probeSourceOrder() []map[string]any {
	probeOrderCache.mu.Lock()
	if probeOrderCache.valid && time.Since(probeOrderCache.at) < probeOrderTTL {
		rows := probeOrderCache.rows
		probeOrderCache.mu.Unlock()
		return rows
	}
	probeOrderCache.mu.Unlock()

	// 回源期间不持锁：查询可能几十毫秒，没必要让其它调用排队。
	rows, err := a.loadProbeSourceOrder()
	if err != nil {
		// 查询失败不缓存空结果：一次抖动不该让补探停一小时。
		// 返回上一份快照（可能已过期）比返回空更安全。
		probeOrderCache.mu.Lock()
		stale := probeOrderCache.rows
		probeOrderCache.mu.Unlock()
		return stale
	}
	probeOrderCache.mu.Lock()
	probeOrderCache.rows = rows
	probeOrderCache.at = time.Now()
	probeOrderCache.valid = true
	probeOrderCache.mu.Unlock()
	return rows
}

// capabilityKnownCached 该源该模型是否已有结论（只读 L1/Redis，不查库）
//
// 补探调度每分钟要扫一遍候选，不能为每个模型挂一次查询：
// Redis 探测缓存与 model_meta 全量表都在内存/Redis 里，读它们是常数级。
func (a *App) capabilityKnownCached(sourceID int, model string) bool {
	if a.CachedThinkCapability(sourceID, model).Known() {
		return true
	}
	_, ok := a.effortJSONCapability(sourceID, model)
	return ok
}

// loadProbeSourceOrder 回源算顺序（只在快照过期时调用，每小时最多一次）
func (a *App) loadProbeSourceOrder() ([]map[string]any, error) {
	return a.DB.Query(
		`SELECT s.id, s.name, s.models, s.protocol, COALESCE(v.n, 0) AS recent
		   FROM api_sources s
		   LEFT JOIN (
		     SELECT source_id, COUNT(*) AS n FROM request_logs
		      WHERE created_at >= NOW() - INTERVAL 24 HOUR
		      GROUP BY source_id
		   ) v ON v.source_id = s.id
		  WHERE s.status = 1
		  ORDER BY recent DESC, s.id`)
}
