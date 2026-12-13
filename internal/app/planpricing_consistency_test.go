// 商品额度与当前价格的一致性回归测试（2026-12-06）。
//
// ## 这份测试防的是什么
//
// price_rules 与 products.token_limit 是**两处独立维护的数据**：
// 前者是上游成本价，后者是「卖这个价该给多少量」。改一处不改另一处，
// 就会出现「用户付 9.8 元，页面复算说该给 2172 万，实际只有 1630 万」。
//
// 这不是假设，是真实发生过的事故：2026-12-06 把 deepseek-flash 改成
// 八折（1.6 → 1.28）后，商品额度仍按旧价标定，每个商品都少给 25%。
// 页面上的换算器读的是**新价**，于是用户自己一算就对不上。
//
// ## 判据
//
// 对每个在售 quota 商品，反算它的实际单价，必须等于
// 「按量单价 × 该档折扣」。容差 1%：商品额度取整到个位，
// 且不同档位折扣不同，容差太紧会让「改一分钱售价」也报红。
package app

import (
	"math"
	"testing"
)

// TestProductTokenLimitMatchesCurrentPricing 在售商品额度必须与当前价一致
//
// 依赖真库（读 price_rules 与 products）。连不上就跳过。
func TestProductTokenLimitMatchesCurrentPricing(t *testing.T) {
	a := newProductTestApp(t)
	if !a.columnExists("products", "token_limit") {
		t.Skip("测试库无 token_limit 列，跳过")
	}

	// 取当前基准价（与后台换算器、用户端说明卡同一个来源）
	basis, ok := a.PlanPricing()
	if !ok {
		t.Skip("读不到基准费率（price_rules 无 deepseek-flash），跳过")
	}
	paygUnit := PlanBaselineUnitPrice(basis)
	if paygUnit <= 0 {
		t.Skip("基准单价算不出来，跳过")
	}

	// remark 也要取：2026-12-08 起货架上有两版包（全峰版 / 峰谷各半版），
	// 两者用不同的标定基准。不取 remark 就分不出是哪种，只能按全峰版校验，
	// 均衡版会整片报红——那是假警报，会训练人「看到红就跳过」。
	rows, err := a.DB.Query(
		"SELECT id, name, tier_mask, price_fen, token_limit, remark FROM products " +
			"WHERE kind = 'quota' AND enabled = 1")
	if err != nil {
		t.Skipf("查商品失败，跳过：%v", err)
	}
	if len(rows) == 0 {
		t.Skip("没有在售 quota 商品，跳过")
	}

	// ## 2026-12-06 断言目标变更（商业模式变更，不是修 bug）
	//
	// 旧断言：包价 = 按量价 × 档位折扣（0.7 / 0.6）。那是「包比按量便宜
	// 固定百分比」的定价法。
	//
	// 新断言：包额度 = 售价 ÷ (PlanBaseUnit × 包倍率)，其中 PlanBaseUnit
	// 是**上游成本**（官方峰价加权 0.1518），不是按量售价。两种模型的
	// 包额度必然不同——旧模型下包价跟随按量价，新模型下包价跟随成本。
	//
	// 改成按 PlanBaseUnit 校验，才能钉住「用户按页面复算能对上」这件事
	// （这正是原测试的初衷，只是公式换了）。
	// 倍率从实现里读，不在这里硬编码副本：写死的话每次调倍率都要改测试，
	// 而「改测试让它通过」正是最该避免的动作（2026-12-07 已漂移过一次）。
	tierMult := PlanTierMultiplierMap()
	for _, row := range rows {
		id := intOf(row, "id")
		mask := intOf(row, "tier_mask")
		fen := intOf(row, "price_fen")
		tok := int64Of(row, "token_limit")
		if fen <= 0 || tok <= 0 {
			continue
		}
		mult, ok := tierMult[mask]
		if !ok {
			continue
		}
		// 标定基准按商品版本取，走统一判据 PlanVersionOfRemark：
		// 全峰版 0.20561 / 均衡版 0.15416（初级中级 0.17879）/ 谷价版 0.10280。
		// 只判均衡版会漏掉谷价版——它按谷价基准标定，额度约为全峰版 2 倍，
		// 按全峰基准校验会被报成「偏差 100%」，而商品其实是对的。
		base := PlanBaseUnitByVersion(PlanVersionOfRemark(strOf(row, "remark")), mask)
		// 期望额度 = 售价 ÷ (基准单价 × 包倍率) × 计费token系数
		//
		// 2026-12-07：token_limit 改为按**计费 token**标定（未命中 + 输出 +
		// 缓存/10）。产品决策不再拆三项，改为单一合计池——三项独立扣减会在
		// 「命中额度先耗尽」时停掉包，而重度缓存用户（命中率 96%+）最先撞上。
		//
		// 所以额度 = 原始 token 额度 × planBillPerRaw()，后者正是
		// 「每 1 原始 token 折多少计费 token」（93/6/1 下 = 0.163）。
		wantTok := float64(fen) / 100 / (base * mult) * 1e6 * planBillPerRaw()
		if wantTok <= 0 {
			continue
		}
		diff := math.Abs(float64(tok)-wantTok) / wantTok
		// 取整会带来极小误差（round 到整数），1% 容差足够
		if diff > 0.01 {
			t.Errorf("商品 #%d「%s」额度与基准价不符：实际 %d，应 %.0f（偏差 %.2f%%）。"+
				"基准价或包倍率改动后必须同步重算 token_limit",
				id, strOf(row, "name"), tok, wantTok, diff*100)
		}
	}
	_ = paygUnit // 保留读取，确保基准可用（读不到会 Skip）
}

// TestPlanPricingBasisReadsLivePrice 基准价必须来自 price_rules 而不是常量
//
// 若哪天有人把价格写回代码常量，这条会立刻报红：断言读到的价与
// price_rules 里 deepseek-flash 那一行一致。
func TestPlanPricingBasisReadsLivePrice(t *testing.T) {
	a := newProductTestApp(t)
	basis, ok := a.PlanPricing()
	if !ok {
		t.Skip("读不到基准费率，跳过")
	}
	pr := a.priceRuleNoCache(0, canonFlash)
	if pr == nil {
		t.Skip("price_rules 无 deepseek-flash 行，跳过")
	}
	if math.Abs(basis.PeakInput-pr.PeakInput) > 1e-9 {
		t.Errorf("下发的峰价 %.6f 与 price_rules 的 %.6f 不一致 —— "+
			"价格必须实时读库，不能是代码常量", basis.PeakInput, pr.PeakInput)
	}
	if basis.PeakShare <= 0 || basis.PeakShare > 1 {
		t.Errorf("峰占比应在 (0,1] 内，实际 %v", basis.PeakShare)
	}
	// 峰占比必须由 billingPeakHours 实算，不能是写死的 0.5
	if math.Abs(basis.PeakShare-0.5) < 1e-9 {
		t.Error("峰占比等于 0.5 —— 很可能是把「各取一半」的旧假设写回来了")
	}
}
