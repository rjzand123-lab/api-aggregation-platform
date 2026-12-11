// 包额度按「官方八折」新基准重算的一次性数据迁移（2026-12-10）。
//
// ## 为什么需要这一次（与 v2 的区别）
//
// v2（migrate_planbase_v2.go）解决的是「成色 93/6/1 → 92/7/1」，
// 基准 0.1518 → 0.1644。本次解决的是另一件事：**峰价被打了两次八折**。
//
// 2026-12-06 那次「改成八折」只把峰价从 1.60 压到 1.28，谷价 0.80 原地不动，
// 于是库里峰谷比变成 1.6，而官方是 2.0。本次把峰价修正为官方八折
// （1.60/6.40/0.032），基准随之 0.1644 → 0.20561。
//
// 同时包倍率从 0.55/0.845/1.28/1.80 改为 0.24444/0.37556/0.56889/0.80
// （见 planmultiplier_tier.go）。两者叠加，同一售价给多少额度必须重算。
//
// ## 为什么不能复用 v2
//
// v2 的幂等标记 plan_base_unit_v2 早已是 1，它不会再执行。而且 v2 只认
// PlanBaseUnit 一个基准，**不区分全峰版与均衡版**——均衡版商品（备注含
// 「峰谷各半版」）在 v2 里会被按全峰基准算错。本次按 PlanBaseUnitForProduct
// 取基准，两版各自正确。
//
// ## 为什么存量批次**不**跟着改
//
// 用户已经付过钱的额度不缩：那是「按当时公布的数字卖出去的量」，
// 事后调低等于单方面改合同。本迁移只动 products（未售出的货），
// 不动 user_extra_grant_batches。新卖出的包从商品行复制额度，
// 因此自动按新基准。
//
// ## 幂等
//
// 以 settings 标记 plan_base_unit_v3 为准。重算本身幂等（同一售价同一
// 倍率永远算出同一个数），标记写失败时下次启动重跑无害。
package app

import "math"

// planBaseV3MarkKey settings 键：商品额度是否已按「官方八折」基准重算
const planBaseV3MarkKey = "plan_base_unit_v3"

// MigratePlanBaseUnitV3 按当前基准与包倍率重算在售额度包商品（幂等，只跑一次）
//
// 返回 (本次是否实际执行, 调整的商品行数, 错误)。
//
// 调用点：紧跟在 MigratePlanBaseUnitV2 之后（见 migrate_part3.go）。
// 顺序不能反：v2 是历史迁移，只在新库首次启动时跑一次；v3 覆盖它的结果，
// 所以 v3 必须在后。
func (a *App) MigratePlanBaseUnitV3() (bool, int64, error) {
	if a.SettingGet(planBaseV3MarkKey, "") == "1" {
		return false, 0, nil
	}
	if a.DB == nil {
		return false, 0, nil
	}
	// remark 必须取：均衡版与全峰版用不同基准（见 PlanBaseUnitForProduct）。
	// 不取会把均衡版按全峰基准算，额度整体偏少 25%——而这是静默的。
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
			// 档位不在四档表里（历史脏数据）：不动它。
			// 猜一个倍率会让某个包的额度凭空变掉，而没有任何人知道原因。
			continue
		}
		// 版本判定用统一出口 PlanVersionOfRemark（谷价版优先 → 均衡版 → 全峰版）：
		// 之前这里自带的本地 versionOfRemark 只认均衡/全峰两版，2026-12-11 加了
		// 谷价版之后，注释里所谓「与 PlanVersionOf 同一条判据」就名存实亡了——
		// 本地函数漏掉谷价版，迁移会把谷价商品按全峰基准算（少给一半额度，
		// 静默、不报错）。现在迁移、重算、发货、下发共用同一判据。
		//
		// 顺带说明：v3/v4 的 settings 标记在线上已是 1，正常情况下不会再执行；
		// 但同一判据依然要改，否则新库首次启动（无标记）时历史谷价商品会被
		// 算成半额额度。
		base := PlanBaseUnitByVersion(PlanVersionOfRemark(strOf(row, "remark")), mask)
		if base <= 0 {
			continue
		}
		// 与 v2 同样用 ROUND 而不是截断：截断会让每个包比脚本算出的少 1 个
		// token，「脚本 CSV」「库里商品」「测试期望」三者一旦差 1 就要重新对账。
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
	if err := a.SettingPut(planBaseV3MarkKey, "1"); err != nil {
		return true, n, err
	}
	return true, n, nil
}
