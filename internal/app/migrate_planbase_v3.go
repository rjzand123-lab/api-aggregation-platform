// 包额度按「官方八折」新基准重算的一次性数据迁移（2026-12-10）。
//
// 详细决策记录已移入知识库与提交说明。
package app

import "math"

// planBaseV3MarkKey settings 键：商品额度是否已按「官方八折」基准重算
const planBaseV3MarkKey = "plan_base_unit_v3"

// MigratePlanBaseUnitV3 按当前基准与包倍率重算在售额度包商品（幂等，只跑一次）
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) MigratePlanBaseUnitV3() (bool, int64, error) {
	return a.migratePlanBaseRecompute(planBaseV3MarkKey)
}

// migratePlanBaseRecompute 按当前基准与包倍率重算在售额度包商品（幂等，只跑一次）
//
// 2026-12-19 审查修复：v3 与 v5 的函数体几乎相同，只差 settings 标记键；
// 统一到这一处，避免新增版本继续复制。
func (a *App) migratePlanBaseRecompute(markKey string) (bool, int64, error) {
	if a.SettingGet(markKey, "") == "1" {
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
	if err := a.SettingPut(markKey, "1"); err != nil {
		return true, n, err
	}
	return true, n, nil
}
