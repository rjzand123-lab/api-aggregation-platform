// request_id 列存在性与写入参数：迁移后新增列，发版窗口缺列时日志不能整条失败。
package app

// requestIDColumnReady 检查 request_logs.request_id 列是否已存在（同 pendingLogColumnReady 的缓存模式）：
// 列一旦建好本进程不再回查；未建列时每次查 information_schema（仅发版窗口）。
func (a *App) requestIDColumnReady() bool {
	if a == nil || a.DB == nil {
		return false
	}
	if a.requestIDColOK {
		return true
	}
	row, err := a.DB.QueryRow(
		"SELECT COUNT(*) c FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'request_logs' AND COLUMN_NAME = 'request_id'")
	if err != nil || intOf(row, "c") <= 0 {
		return false
	}
	a.requestIDColOK = true
	return true
}

// requestIDColumnArg 列存在且请求 ID 非空时返回写入参数（true=要带 request_id 列）
func (a *App) requestIDColumnArg(requestID string) (any, bool) {
	if requestID == "" || !a.requestIDColumnReady() {
		return nil, false
	}
	return truncateUTF8(requestID, 64), true
}
