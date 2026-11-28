// 用户端日志页顶部的钱包金额条（余额 / 今日消费 / 累计消费）。
//
// 为什么放在日志页（2026-11-28 需求）：排查请求时最常同时想知道「这次花了
// 多少、我还剩多少」。以前必须先切到钱包页看余额、再切回来对账，三个数搬
// 过来就省掉这一步。钱包页本身保留——签到、卡密兑换、额度包、余额流水
// 这些日志页用不上的内容还在那边。
//
// 口径必须与钱包页一致，否则用户会看到「日志页说花了 1 块、钱包页说 0.8
// 块」，比不显示更糟：
//   - 余额走 App.BillingWallet（含赠送批次过期清零，见 internal/app/balance.go）
//   - 消费走 balance_logs 的 type='consume' 求和（与 userwallet.go 的
//     walletSpent 同源，只是这里不查分项）
package httpsrv

import "net/http"

// userLogAmountsIfBillable 按模式决定是否下发金额条
//
// 自用模式下「余额/消费」整套付费运营概念都不存在（钱包页、余额路由、卡密
// 都被 selfUseHiddenRoutes / selfUseHiddenPages 隐藏）。日志页本身在自用模式
// 仍然可用（它是排障工具，与计费无关），但金额条必须跟着消失——否则用户在
// 日志页顶部看到一个「余额」，等于把已隐藏的钱包体系从侧面暴露出来。
//
// 返回 nil 时前端不渲染金额条（前端按 amounts 是否存在判断，见 user-logs.js）。
func (s *Server) userLogAmountsIfBillable(r *http.Request, uid int) map[string]any {
	if s.selfUseShrink(r) {
		return nil
	}
	return s.userLogAmounts(uid)
}

// userLogAmounts 组装金额条数据
//
// 只取三个数，不做 walletSpent 的分项反算（未命中 / 命中缓存 / 输出三项金额）：
// 那是钱包页「消费统计」卡片才用的口径，日志页不展示，带上等于白算一遍。
//
// uid 必须由调用方从会话取，禁止从请求参数来——金额条和日志列表一样只能
// 是「自己的」。
func (s *Server) userLogAmounts(uid int) map[string]any {
	out := map[string]any{
		"balance": 0.0,
		"today":   0.0,
		"total":   0.0,
	}
	// 无 App / 无用户时返回零值：金额条是辅助信息，不能因为依赖缺失把
	// 整个日志页打成 500（同时让单元测试可以在没有数据库的情况下跑）
	if s == nil || s.App == nil || uid <= 0 {
		return out
	}
	out["balance"] = s.App.BillingWallet(uid).Balance
	// 今日起点与 walletSpent 同一写法（站点时区的当日 00:00:00）
	todayStart := s.App.Now().Format("2006-01-02") + " 00:00:00"
	row, err := s.App.DB.QueryRow(
		`SELECT COALESCE(SUM(-amount), 0) total,
		        COALESCE(SUM(CASE WHEN created_at >= ? THEN -amount ELSE 0 END), 0) today
		   FROM balance_logs WHERE user_id = ? AND type = 'consume'`,
		todayStart, uid)
	if err != nil || row == nil {
		// 查不到就按 0 展示：金额条是辅助信息，不该让整个日志页 500
		return out
	}
	// moneyOf 而不是 floatOfAny：decimal 列以字符串下发且可能带负号，
	// floatOfAny 会丢符号（见 userwallet.go 的同名说明）。
	out["today"] = moneyOf(row["today"])
	out["total"] = moneyOf(row["total"])
	return out
}
