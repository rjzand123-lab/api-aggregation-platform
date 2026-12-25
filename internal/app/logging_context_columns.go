// request_logs 阶段 5 诊断列（估算值/思考参数/裁剪与预算摘要）的列就绪探测。
//
// 与 logging_identity_columns.go 同一缓存模式：列一旦确认存在本进程不再回查；
// 缺列期间每次回查，写入侧据此省略该列，保证发版窗口日志不整条失败。
package app

// requestLogContextColumnReady 检查 request_logs 某阶段 5 诊断列是否存在。
func (a *App) requestLogContextColumnReady(column string) bool {
	if a == nil || a.DB == nil {
		return false
	}
	switch column {
	case "est_prompt_tokens", "est_completion_tokens", "est_estimator_id",
		"thinking_spec_json", "thinking_downgrade", "context_trim_json", "context_budget_json":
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

// logContextColumnArg 诊断值非空且列存在时返回 (值, true)；否则 (nil, false)。
//
// 估算值用 -1 表示「未估算」而不是 0：0 是合法的估算结果，空串同理。
func (a *App) logContextIntArg(column string, v int) (any, bool) {
	if v <= 0 || !a.requestLogContextColumnReady(column) {
		return nil, false
	}
	return v, true
}

// logContextTextArg 文本诊断值非空且列存在时返回 (值, true)。
func (a *App) logContextTextArg(column, v string) (any, bool) {
	if v == "" || !a.requestLogContextColumnReady(column) {
		return nil, false
	}
	return v, true
}
