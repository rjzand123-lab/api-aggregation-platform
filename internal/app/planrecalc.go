// 按当前额度包参数重算在售商品（2026-12-11）。
//
// ## 为什么需要手动重算
//
// 参数可配之后，「改参数」与「改商品额度」是两件事，必须分开：
//
//	改参数        → 之后**新建**的商品按新参数算；已卖出的额度一分不动
//	点重算        → 把**在售**商品的 token_limit 按当前参数重算一遍
//
// 需求方明确选了「只影响之后新建或手动改价的商品」：参数填错时不会
// 一次性改动整个货架，也不会有用户看到「我刚买的包额度变了」。
//
// ## 与启动迁移 v2/v3/v4 的区别
//
// 那三个迁移是「一次性、带 settings 标记、启动时自动跑」，用于把历史
// 商品对齐到当时的标定口径。本函数是**可反复执行**的手动动作，
// 没有标记、不自动跑——它回答的是「现在这个参数，货架该是什么样」。
//
// 两者的算术必须同源：都调 PlanBaseUnitByVersion × PlanTierMultiplierMap，
// 再按同一个四舍五入算 want。否则会出现「迁移算一套、重算算另一套」，
// 而两边都自洽，只有用户拿计算器验的时候才发现。
//
// ## 为什么不动已售批次
//
// 用户买到手的额度存在 user_extra_grant_batches，是发货时的快照。
// 改商品行不会碰到它——这正是「已卖出的不缩水」的实现方式，
// 不是靠额外判断，而是**根本没有写那张表的代码**。
package app

import "math"

// RecalcPlanProducts 按当前参数重算全部在售额度包商品的 token_limit
//
// 返回 (改动的商品数, 跳过的商品数, 错误)。跳过 = 额度已等于目标值，
// 或该行缺价格/档位/基准（脏数据，不猜，留给人工看）。
//
// 只处理 kind='quota' 且 price_fen>0 的行：其它商品（月卡、余额充值）
// 不按额度包公式标定，重算会把它们的额度算成 0。
func (a *App) RecalcPlanProducts() (changed int64, skipped int64, err error) {
	if a.DB == nil {
		return 0, 0, nil
	}
	rows, err := a.DB.Query(
		"SELECT id, price_fen, tier_mask, token_limit, remark FROM products " +
			"WHERE kind = 'quota' AND price_fen > 0")
	if err != nil {
		return 0, 0, err
	}
	// 参数只取一次快照：循环里每行都读一次设置会让 13 个键被读几十遍，
	// 更糟的是中途参数被改会导致「同一批商品按两套参数算」。
	p := a.PlanParams()
	mult := p.TierMultiplierMap()
	for _, row := range rows {
		mask := intOf(row, "tier_mask")
		fen := intOf(row, "price_fen")
		tok := int64Of(row, "token_limit")
		m, ok := mult[mask]
		if !ok || fen <= 0 || tok <= 0 {
			skipped++
			continue
		}
		// 判版本走 PlanVersionOfRemark：谷价版（备注含「谷价版」）会被认出来、
		// 用谷价基准重算。之前这里复用的是 v3 迁移里的本地 versionOfRemark，
		// 它只认均衡/全峰两版——谷价商品会被按全峰基准算，等于同一个价
		// 给回一半额度，且不报错。与迁移、发货、下发共用统一判据后，
		// 重算结果才可能和用户端展示对得上。
		base := p.BaseUnitByVersion(PlanVersionOfRemark(strOf(row, "remark")), mask)
		if base <= 0 || m <= 0 {
			skipped++
			continue
		}
		want := int64(math.Round(float64(fen) / 100 / (base * m) * 1e6 * p.BillPerRaw))
		if want <= 0 || want == tok {
			skipped++
			continue
		}
		if _, _, err := a.DB.Exec(
			"UPDATE products SET token_limit = ? WHERE id = ?", want, intOf(row, "id")); err != nil {
			return changed, skipped, err
		}
		changed++
	}
	return changed, skipped, nil
}
