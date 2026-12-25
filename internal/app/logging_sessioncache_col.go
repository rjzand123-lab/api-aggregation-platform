// request_logs.session_cache_source 列就绪探测（与 logging_identity_columns 同一缓存模式）。
package app

// requestLogSessionCacheColumnReady 检查 cache 来源列是否存在；缺列时省略该列。
func (a *App) requestLogSessionCacheColumnReady() bool {
	if a == nil || a.DB == nil {
		return false
	}
	const column = "session_cache_source"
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
