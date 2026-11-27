// 钱包页用的用户等级读取（消费去向展示需要「用户等级」判断是否跨档）。
//
// 为什么单独成文件：userwallet.go 已经承担 route=wallet 的组装职责，
// 再塞一个带 SQL 的取值函数会越过「一个文件一个职责」的边界。
//
// 关联：internal/app/billingspendtiers.go（消费去向聚合）、
// internal/httpsrv/userwallet.go（响应组装调用点）。
package httpsrv

import "aiapigo/internal/app"

// walletSpendTiers 组装「消费去向」区块的数据
//
// 只取今日 + 本月两段：累计口径对用户判断「最近为什么变贵了」没有帮助，
// 且累计跨度大时历史费率变更会让倍率反算失真（Base 校准不出来）。
// 取不到数据时给空数组，前端据此隐藏该区块，不会因少字段而整页崩。
func (s *Server) walletSpendTiers(uid int, todayStart, monthStart string) map[string]any {
	level := s.walletUserLevel(uid)
	todayRows, todayTotal, todayCross := s.App.SpendTiers(uid, level, todayStart)
	monthRows, monthTotal, monthCross := s.App.SpendTiers(uid, level, monthStart)
	return map[string]any{
		"level":        level,
		"today":        todayRows,
		"today_total":  todayTotal,
		"today_cross":  todayCross,
		"month":        monthRows,
		"month_total":  monthTotal,
		"month_cross":  monthCross,
		"factor_table": app.CrossTierFactorTable(),
	}
}

// walletUserLevel 读用户等级（users.level），读不到按 0（初级）处理。
//
// 为什么要容错而不是报错：等级只影响「是否标记为跨档」这一展示语义，
// 不影响任何金额（金额全部来自流水）。为了一个展示字段让整个钱包接口
// 失败是不划算的——读不到就按最低等级，用户看到的是「有跨档提示」，
// 方向上是多提示而不是隐瞒。
func (s *Server) walletUserLevel(uid int) int {
	if uid <= 0 {
		return 0
	}
	row, err := s.App.DB.QueryRow("SELECT level FROM users WHERE id = ? LIMIT 1", uid)
	if err != nil || row == nil {
		return 0
	}
	return intOfAny(row, "level")
}
