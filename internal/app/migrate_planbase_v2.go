// 包额度按新基准价 0.1644 重算的一次性数据迁移（2026-12-07）。
//
// ## 为什么必须有这一步
//
// 2026-12-07 需求方把做包的成色从 93/6/1 改成 92/7/1（「缓存命中稍微降低
// 一点，未命中依旧是那个比例，输出按 1% 计算」）。基准价随之从 0.1518
// 涨到 0.1644——同一售价能给的额度少 7.7%。
//
// 但库里 24 个在售商品的 token_limit 是按旧基准算死的整数。只改代码不改
// 数据，后果是「页面按新基准说这个价该给 110,595,001，商品卡却写着
// 119,774,823」：用户一复算就差 8.3%，而我们的成本核算按新基准走，
// 中间那 8.3% 就是每单净亏的量。planpricing_consistency_test.go 盯的
// 正是这件事，它会直接报红。
//
// ## 为什么存量批次**不**跟着缩
//
// 用户已经付过钱的额度不缩：那是「按当时公布的数字卖出去的量」，
// 事后调低等于单方面改合同，客诉成本远大于省下的上游成本。
// 所以本迁移只动 products（未售出的货），不动 user_extra_grant_batches。
//
// 新卖出去的包从商品行复制额度，因此自动按新基准——不需要额外分支。
//
// ## 幂等
//
// 以 settings 标记 plan_base_unit_v2 为准。重算本身是幂等的（同一售价
// 同一倍率永远算出同一个数），所以标记写失败时下次启动重跑无害，
// 这一点比「乘系数」类迁移安全得多。
package app

import "math"

// planBaseV2MarkKey settings 键：商品额度是否已按 0.1644 重算
const planBaseV2MarkKey = "plan_base_unit_v2"

// MigratePlanBaseUnitV2 按当前 PlanBaseUnit 重算在售额度包商品（幂等，只跑一次）
//
// 返回 (本次是否实际执行, 调整的商品行数, 错误)。
//
// 调用点：RunMigrations 的额度单位换算之后——那个迁移改的是「额度的量纲」，
// 本迁移改的是「同一售价给多少量」，两者互不依赖，但都必须在启动日志里
// 紧挨着出现，便于一眼看出「这次启动额度变了多少」。
func (a *App) MigratePlanBaseUnitV2() (bool, int64, error) {
	if a.SettingGet(planBaseV2MarkKey, "") == "1" {
		return false, 0, nil
	}
	if a.DB == nil {
		return false, 0, nil
	}
	rows, err := a.DB.Query(
		"SELECT id, price_fen, tier_mask, token_limit FROM products " +
			"WHERE kind = 'quota' AND price_fen > 0")
	if err != nil {
		return true, 0, err
	}
	mult := PlanTierMultiplierMap()
	var n int64
	for _, row := range rows {
		mask := intOf(row, "tier_mask")
		fen := intOf(row, "price_fen")
		tok := int64Of(row, "token_limit")
		m, ok := mult[mask]
		if !ok || fen <= 0 || tok <= 0 {
			// 档位不在四档表里（历史脏数据）：不动它。
			// 猜一个倍率会让某个包的额度凭空变掉，而没有任何人知道原因。
			continue
		}
		// 必须 ROUND 而不是截断：截断会让每个包比脚本算出的少 1 个 token，
		// 而「脚本重算的 CSV」「库里的商品」「测试里的期望值」三者一旦差 1，
		// 每次改基准价都要重新对一遍账，那正是这个迁移要消灭的活。
		want := int64(math.Round(float64(fen) / 100 / (planParams().BaseUnit * m) * 1e6 * planBillPerRaw()))
		if want <= 0 || want == tok {
			continue
		}
		if _, _, err := a.DB.Exec(
			"UPDATE products SET token_limit = ? WHERE id = ?", want, intOf(row, "id")); err != nil {
			return true, n, err
		}
		n++
	}
	if err := a.SettingPut(planBaseV2MarkKey, "1"); err != nil {
		return true, n, err
	}
	return true, n, nil
}
