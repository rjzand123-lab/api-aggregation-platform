// DeepSeek Flash 峰价修正为官方八折（2026-12-11）。
//
// 2026-12-10 曾把代码里的标定锚价改为 1.601304 / 0.032026 / 6.405216，
// 但 price_rules 表里的实际挂牌价仍是 2026-12-06 的 1.28 / 0.0256 / 5.12。
// 结果是：商品额度按新基准算，用户端「本站按量」却读旧价，对比的分母
// 与额度公式不是同一套。
//
// 本迁移只更新**精确等于旧错误值**的行。管理员后来手工调过的价格不匹配
// WHERE 条件，不会被覆盖。settings 标记保证只尝试一次；即使没有标记，
// UPDATE 本身也只在旧值上生效，重复执行不会改动新价。
package app

import "log"

const planPeakPriceFixMark = "plan_peak_price_official80_v1"

// MigratePlanPeakPriceOfficial80 修正 DeepSeek Flash 家族的峰价
//
// 返回 ran 表示本次是否执行过（用于日志），n 为实际更新行数。
func (a *App) MigratePlanPeakPriceOfficial80() (ran bool, n int64, err error) {
	if a.SettingGet(planPeakPriceFixMark, "") == "1" {
		return false, 0, nil
	}
	if a.DB == nil {
		return false, 0, nil
	}
	affected, _, err := a.DB.Exec(
		"UPDATE price_rules SET input_price = ?, cached_price = ?, output_price = ? "+
			"WHERE input_price = 1.280000 AND cached_price = 0.025600 "+
			"AND output_price = 5.120000 AND input_price_offpeak = 0.800000 "+
			"AND output_price_offpeak = 3.200000",
		1.601304, 0.032026, 6.405216)
	if err != nil {
		return true, 0, err
	}
	n = affected
	if err := a.SettingPut(planPeakPriceFixMark, "1"); err != nil {
		return true, n, err
	}
	log.Printf("migrate: DeepSeek 峰价修正为官方八折，更新 %d 条价格规则", n)
	return true, n, nil
}
