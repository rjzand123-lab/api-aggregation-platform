// 用户端钱包「全部明细 / 按天汇总」分页查询（route=wallet 的两种列表模式）。
//
// 从 userwallet.go 拆出：两者都是「COUNT 算页数 → 取一页行 → 转前端字段」的同类
// 逻辑，与概览统计（金额合计、分项拆额）职责不同，混在一个文件里会让
// 「钱包数据结构」与「分页列表查询」互相遮挡。
//
// 关联：internal/httpsrv/userwallet.go（walletPayload 调用入口、共用工具）、
// static/js/user-wallet.js（表格列顺序与字段名一一对应）。
package httpsrv

// walletDays 按天汇总：一天一行（请求次数 + 消费 + 入账 + 总笔数）
//
// 前端点行会打开当天明细弹窗（route=wallet_day），故日期必须输出 "YYYY-MM-DD"。
func (s *Server) walletDays(uid, page int) ([]map[string]any, int, int, error) {
	pages, err := s.walletPages(
		"SELECT COUNT(DISTINCT DATE(created_at)) c FROM balance_logs WHERE user_id = ?", uid)
	if err != nil {
		return nil, 0, 0, err
	}
	page = clampPage(page, pages)
	rows, err := s.App.DB.Query(
		`SELECT DATE(created_at) d,
		        SUM(type = 'consume') req_count,
		        COALESCE(SUM(CASE WHEN type = 'consume' THEN -amount ELSE 0 END), 0) spent,
		        COALESCE(SUM(CASE WHEN amount > 0 THEN amount ELSE 0 END), 0) income,
		        COUNT(*) total_count
		 FROM balance_logs WHERE user_id = ?
		 GROUP BY DATE(created_at) ORDER BY d DESC LIMIT ? OFFSET ?`,
		uid, walletPerPage, (page-1)*walletPerPage)
	if err != nil {
		return nil, 0, 0, err
	}
	days := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		days = append(days, map[string]any{
			"d":           walletDayText(r["d"]),
			"req_count":   intOfAny(r, "req_count"),
			"spent":       moneyOf(r["spent"]),
			"income":      moneyOf(r["income"]),
			"total_count": intOfAny(r, "total_count"),
		})
	}
	return days, page, pages, nil
}

// walletLogs 全部明细：逐条流水（含 token 明细，前端表格按此渲染）
func (s *Server) walletLogs(uid, page int) ([]map[string]any, int, int, error) {
	pages, err := s.walletPages("SELECT COUNT(*) c FROM balance_logs WHERE user_id = ?", uid)
	if err != nil {
		return nil, 0, 0, err
	}
	page = clampPage(page, pages)
	rows, err := s.App.DB.Query(
		`SELECT type, amount, balance_after, grant_part, model, prompt_tokens,
		        completion_tokens, cached_tokens, remark, created_at
		 FROM balance_logs WHERE user_id = ? ORDER BY id DESC LIMIT ? OFFSET ?`,
		uid, walletPerPage, (page-1)*walletPerPage)
	if err != nil {
		return nil, 0, 0, err
	}
	logs := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		logs = append(logs, map[string]any{
			"type":              strOf(r, "type"),
			"amount":            moneyOf(r["amount"]),
			"balance_after":     moneyOf(r["balance_after"]),
			"grant_part":        moneyOf(r["grant_part"]),
			"model":             strOf(r, "model"),
			"prompt_tokens":     intOfAny(r, "prompt_tokens"),
			"completion_tokens": intOfAny(r, "completion_tokens"),
			"cached_tokens":     intOfAny(r, "cached_tokens"),
			"remark":            strOf(r, "remark"),
			"created_at":        strOf(r, "created_at"),
		})
	}
	return logs, page, pages, nil
}
