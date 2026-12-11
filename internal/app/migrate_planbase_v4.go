// 四档包倍率按「利润优先」定稿后的商品额度重算（2026-12-11）。
//
// ## 为什么需要这次迁移
//
// v3 落地后，四档倍率又经过两轮约束验算，最终定为
// 0.400 / 0.410 / 0.466 / 0.477（见 planmultiplier_tier.go）。
// 其中初级先从 0.2444 上调以通过「一半走官方仍保本」，随后四档
// 都按「满足约束前提下尽量让利最少」重新取值。只改代码不会重跑
// v3（它的 settings 标记已经是 1），所以需要 v4。
//
// ## 为什么全量扫描而不是只改初级
//
// 最终值与 v3 注释里的旧表不同，四档都可能需要重算。全量扫描后，
// 额度已经等于目标值的商品会跳过 UPDATE，因此不会产生无意义写入。
//
// ## 为什么存量批次不动
//
// 用户已付钱的额度不缩。本迁移只改 products（未售出的货）。
// 新卖出的包从商品行复制额度，自动按新值。
//
// ## 幂等
//
// 以 settings 标记 plan_base_unit_v4 为准。重算本身幂等；标记写失败
// 时下次启动重跑，也只会跳过已相等的行。
package app

import "math"

// planBaseV4MarkKey settings 键：初级档倍率上调后的额度是否已重算
const planBaseV4MarkKey = "plan_base_unit_v4"

// MigratePlanBaseUnitV4 按当前倍率重算在售额度包商品（幂等，只跑一次）
//
// 与 v3 的区别：v3 只在**基准变化**时全量重算；本次只有初级档倍率变了，
// 所以本迁移也走全量重算（重算结果对未变的档位等于原值，UPDATE 会跳过），
// 但**必须读 remark 区分版本**，否则均衡版会被按全峰基准算错 25%。
func (a *App) MigratePlanBaseUnitV4() (bool, int64, error) {
	if a.SettingGet(planBaseV4MarkKey, "") == "1" {
		return false, 0, nil
	}
	if a.DB == nil {
		return false, 0, nil
	}
	rows, err := a.DB.Query(
		"SELECT id, price_fen, tier_mask, token_limit, remark FROM products " +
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
			continue
		}
		// 版本判定用统一出口 PlanVersionOfRemark（谷价版优先 → 均衡版 → 全峰版，
		// 理由见 migrate_planbase_v3.go 的注释）：三版商品都要按各自的基准重算，
		// 本地另写判据会在加版本时漏掉。
		base := PlanBaseUnitByVersion(PlanVersionOfRemark(strOf(row, "remark")), mask)
		if base <= 0 {
			continue
		}
		want := int64(math.Round(float64(fen) / 100 / (base * m) * 1e6 * planBillPerRaw()))
		if want <= 0 || want == tok {
			continue
		}
		if _, _, err := a.DB.Exec(
			"UPDATE products SET token_limit = ? WHERE id = ?", want, intOf(row, "id")); err != nil {
			return true, n, err
		}
		n++
	}
	if err := a.SettingPut(planBaseV4MarkKey, "1"); err != nil {
		return true, n, err
	}
	return true, n, nil
}
