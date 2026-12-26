// request_logs 身份追溯列与阶段 8 指标列（protocol/upstream_status/retry_count/error_reason/concurrency_at_start）的列就绪探测。
package app

import "sync"

// requestLogColReadyCache 按 (App, 列名) 缓存已确认存在的可选项；false 不缓存，缺列期间每次回查。
var requestLogColReadyCache sync.Map

type requestLogColKey struct {
	app *App
	col string
}

// requestLogColumnReady 检查 request_logs 某迁移列是否存在（仅允许白名单列名）。
func (a *App) requestLogColumnReady(column string) bool {
	if a == nil || a.DB == nil {
		return false
	}
	switch column {
	case "capability_snapshot_id", "upstream_model_version",
		"protocol", "upstream_status", "retry_count", "error_reason", "concurrency_at_start":
	default:
		return false
	}
	key := requestLogColKey{app: a, col: column}
	if _, ok := requestLogColReadyCache.Load(key); ok {
		return true
	}
	row, err := a.DB.QueryRow(
		"SELECT COUNT(*) c FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'request_logs' AND COLUMN_NAME = ?",
		column)
	if err != nil || intOf(row, "c") <= 0 {
		return false
	}
	requestLogColReadyCache.Store(key, true)
	return true
}
