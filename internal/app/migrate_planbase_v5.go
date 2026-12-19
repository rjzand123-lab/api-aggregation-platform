// 额度包额度按 2026-12-16 新口径重算（幂等，只跑一次）。
//
// 基准 0.17400（官方原价 × 95%命中/4.4%未命中/0.6%输出），四档倍率使包 =
// 同价按量 × 1.15。单独开 v5 是因为 v3/v4 的 settings 标记已为 1，改常量不会重算。
package app

// planBaseV5MarkKey settings 键：新口径是否已重算
const planBaseV5MarkKey = "plan_base_unit_v5"

// MigratePlanBaseUnitV5 按当前基准与包倍率重算在售额度包商品（幂等，只跑一次）
func (a *App) MigratePlanBaseUnitV5() (bool, int64, error) {
	return a.migratePlanBaseRecompute(planBaseV5MarkKey)
}
