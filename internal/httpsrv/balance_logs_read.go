// 阶段 6（6.14）管理端/用户端余额流水的读来源切换辅助。
// balance_logs（旧表，15 天清理）与 balance_logs_v2（长期，µ 元列）字段名不同：amount ↔ amount_u、
// balance_after ↔ balance_after_u、grant_part 同值。读接口统一用这里的 amountOf：v2 行取 µ 元列换算成元，
// 旧行按原样 moneyOf；响应字段（amount/balance_after）保持旧口径，前端零改动。
package httpsrv

import "aiapigo/internal/app"

// balanceLogsTable 当前读来源表名：balance_logs_v2（已存在且 v2 开启）或旧表
func (s *Server) balanceLogsTable() string {
	return s.App.BalanceLogsSource()
}

// rowMoneyU 从行里取金额（元）：优先 µ 元列（v2），否则旧 decimal 列
//
// v2 的 amount_u 是 int64 µ 元；旧表 amount 是 decimal 元字符串。
func rowMoneyU(row map[string]any, uCol, legacyCol string) float64 {
	if _, ok := row[uCol]; ok {
		return app.MicroYuanFloat(int64OfAny(row, uCol))
	}
	return moneyOf(row[legacyCol])
}

// int64OfAny 行值 → int64（mydb 文本协议对 bigint 返回 int64，兜底字符串）
func int64OfAny(row map[string]any, key string) int64 {
	v, ok := row[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case uint64:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		return app.ParseInt64(x)
	case []byte:
		return app.ParseInt64(string(x))
	}
	return 0
}
