// request_logs 调度审计列（dispatch_decision_id/session_id/dispatch_strategy）的列就绪探测。
package app

import "sync"

// dispatchLogColReadyCache 按 (App, 列名) 缓存已确认存在的列；false 不缓存，缺列期间每次回查。
var dispatchLogColReadyCache sync.Map

type dispatchLogColKey struct {
	app *App
	col string
}

// requestLogDispatchColumnReady 检查 request_logs 某调度列是否存在（仅白名单列名）。
func (a *App) requestLogDispatchColumnReady(column string) bool {
	if a == nil || a.DB == nil {
		return false
	}
	switch column {
	case "dispatch_decision_id", "session_id", "dispatch_strategy":
	default:
		return false
	}
	key := dispatchLogColKey{app: a, col: column}
	if _, ok := dispatchLogColReadyCache.Load(key); ok {
		return true
	}
	row, err := a.DB.QueryRow(
		"SELECT COUNT(*) c FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'request_logs' AND COLUMN_NAME = ?",
		column)
	if err != nil || intOf(row, "c") <= 0 {
		return false
	}
	dispatchLogColReadyCache.Store(key, true)
	return true
}
