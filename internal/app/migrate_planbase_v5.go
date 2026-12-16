// 额度包额度按 2026-12-16 新口径重算（幂等，只跑一次）。
//
// 基准 0.17400（官方原价 × 95%命中/4.4%未命中/0.6%输出），四档倍率使包 =
// 同价按量 × 1.15。单独开 v5 是因为 v3/v4 的 settings 标记已为 1，改常量不会重算。
package app

import "math"

// planBaseV5MarkKey settings 键：新口径是否已重算
const planBaseV5MarkKey = "plan_base_unit_v5"

// MigratePlanBaseUnitV5 按当前基准与包倍率重算在售额度包商品（幂等，只跑一次）
func (a *App) MigratePlanBaseUnitV5() (bool, int64, error) {
	if a.SettingGet(planBaseV5MarkKey, "") == "1" {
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
	if err := a.SettingPut(planBaseV5MarkKey, "1"); err != nil {
		return true, n, err
	}
	return true, n, nil
}
