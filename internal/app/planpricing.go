// 定价换算参数的**唯一下发点**（2026-12-06）。
//
// ## 为什么要有这个文件
//
// 前端 static/js/plan-pricing.js 曾把 Flash 的峰谷价写死成
// PEAK = {in:1.6, out:6.4, cache:0.032} / OFF = {in:0.8, out:3.2, cache:0.016}。
// 2026-12-06 把 price_rules 改成八折（1.28/5.12/0.0256）后，前端常量
// 没跟着改，于是出现两套并存的换算：
//
//	plan-pricing.js 口径 → Flash 标准价 0.8593 元/百万计费 token
//	price_rules 实际   → Flash 标准价 0.7448 元/百万计费 token
//
// 漂移 15.4%，后果是后台按旧价算出的 token_limit 比应有值少 13.3%，
// 而用户按页面说明复算会对不上。根因是**价格被写在前端**。
//
// 现在价格只从后端来：本文件把「基准模型的挂牌费率 + 峰时占比 + 估算
// 命中率」一起下发，前端 plan-pricing.js 只保留纯公式，不再持有任何价格。
//
// ## 基准模型为什么是 deepseek-flash
//
// 商品表的 token_limit 历来按它标定（占实测流量 99.5%，见 usage_daily_model），
// 且它同时挂在 tier1 与 tier3 两个档位上。换基准会让所有历史商品额度
// 失去可比性，所以这里只取它，不做「自动挑一个代表模型」。
package app

// PlanPricingBasis 定价换算的基准参数（下发给前端 plan-pricing.js）
//
// 字段全部是**原始挂牌价**（元/百万 token），不是折算后的单价：
// 折算公式留在前端纯函数里，与后端 unitFromPriceRule 同源。
// 只下发价格而不下发结论，是为了让前端能对任意模型/任意命中率
// 现场复算，而不是只能显示一个算好的数。
type PlanPricingBasis struct {
	// Model 基准模型名（当前固定 deepseek-flash）
	Model string
	// PeakInput/PeakOutput/PeakCached 高峰挂牌价（元/百万 token）
	PeakInput  float64
	PeakOutput float64
	PeakCached float64
	// OffpeakInput/OffpeakOutput/OffpeakCached 空闲挂牌价；无谷价时等于峰价
	OffpeakInput  float64
	OffpeakOutput float64
	OffpeakCached float64
	// HasOffpeak 该模型是否真的配了谷价（前端据此决定要不要展示峰谷）
	HasOffpeak bool
	// PeakShare 峰时占比（0~1），由 billingPeakHours 实算，见 productquote_peak.go
	PeakShare float64
	// CacheHit 估算缓存命中率（planEstimateCacheHit）
	CacheHit float64
	// OutputRatio 估算输出占输入比（planEstimateOutputRatio）
	OutputRatio float64
	// CacheDivisor 缓存按 1/N 计入额度（tokenPlanCacheDivisor）
	CacheDivisor int64
	// PlanBaseUnit 全峰版的标定基准（元/百万原始 token，0.20561）
	//
	// 2026-12-08 起货架上有两版包（全峰版 / 峰谷各半版），前端画变量表
	// 与对照图都要知道「这个商品用的是哪个基准」。三个数一起下发，
	// 前端不靠比例反推——反推出来的数一旦后端调价就会悄悄错，
	// 而错的表现是「页面写的 B 与卡片上的额度对不上」。
	PlanBaseUnit float64
	// PlanBaseUnitBalanced 均衡版·高级/最高 的基准（0.15416）
	PlanBaseUnitBalanced float64
	// PlanBaseUnitBalancedLite 均衡版·初级/中级 的基准（0.17879）
	PlanBaseUnitBalancedLite float64
	// PlanBaseUnitValley 谷价版基准（元/百万原始 token，0.10280）：全峰版的一半
	//
	// 谷价 = 峰价 ÷ 2 是官方定价规则，标定加权又是线性的，所以基准正好减半。
	// 前提是谷价版批次峰时一分额度都不能用（见 usergrant/peak_cap.go），
	// 否则成本按全峰走、售价按谷价卖。
	PlanBaseUnitValley float64
}

// PlanPricing 读基准模型的挂牌费率，组装下发给前端的参数
//
// 读不到费率时返回**零值 + ok=false**，调用方（userproducts.go 的 estimate 块）
// 应当整块省略而不是下发 0：前端拿到 0 会算出「所有商品都无限划算」，
// 那比不展示更糟（见 productquote_payg.go 里「编一个数字比不显示更糟」）。
//
// 为什么走 priceRuleNoCache 而不是 BillingPrice：报价是低频调用，
// 而且可能在 App 未 Init（l1 为 nil）时被调用，BillingPrice 会空指针。
func (a *App) PlanPricing() (PlanPricingBasis, bool) {
	// 参数走一份快照（2026-12-11 可配化）：命中率、输出占比、四档标定基准
	// 都从后台设置读，空设置回落出厂默认值。一次读全，避免 6 次各自查缓存。
	p := a.PlanParams()
	b := PlanPricingBasis{
		Model:        canonFlash,
		PeakShare:    planPeakShare(),
		CacheHit:     p.CacheHit,
		OutputRatio:  p.OutputRatio,
		CacheDivisor: int64(p.CacheDivisor),
		// 四档标定基准：产品定价决策，与 price_rules（上游价）无关。
		//
		// 谷价版基准 = 全峰版的一半（谷价 = 峰价 ÷ 2，加权线性）。
		// 它成立的前提是谷价版批次峰时一分额度都不扣（usergrant/peak_cap.go）。
		PlanBaseUnit:             p.BaseUnit,
		PlanBaseUnitBalanced:     p.BaseUnitBalanced,
		PlanBaseUnitBalancedLite: p.BaseUnitBalancedLite,
		PlanBaseUnitValley:       p.BaseUnitValley,
	}
	pr := a.priceRuleNoCache(0, b.Model)
	if pr == nil {
		return b, false
	}
	b.PeakInput, b.PeakOutput, b.PeakCached = pr.PeakInput, pr.PeakOutput, pr.PeakCached
	b.OffpeakInput, b.OffpeakOutput, b.OffpeakCached = pr.OffpeakInput, pr.OffpeakOutput, pr.OffpeakCached
	b.HasOffpeak = pr.HasOffpeak
	// 三档费率全为 0 说明这一行没配价（price_rules 的默认值），
	// 下发它会让前端算出 0 单价——按「读不到」处理。
	if b.PeakInput <= 0 && b.PeakOutput <= 0 && b.PeakCached <= 0 {
		return b, false
	}
	return b, true
}

// PlanPricingMap 把 PlanPricing 结果转成可直接 apiOK 的 map（字段名即前端契约）
//
// 单独一个方法而不是让 handler 手写 map：字段名是前端契约（plan-pricing.js
// 的 applyBasis 逐个读），写错一个键前端就静默退回旧常量——那正是本次
// 要消灭的失败模式，所以只在**一个地方**拼这张表。
func (b PlanPricingBasis) PlanPricingMap() map[string]any {
	return map[string]any{
		"model":         b.Model,
		"peak":          map[string]any{"input": b.PeakInput, "output": b.PeakOutput, "cached": b.PeakCached},
		"offpeak":       map[string]any{"input": b.OffpeakInput, "output": b.OffpeakOutput, "cached": b.OffpeakCached},
		"has_offpeak":   b.HasOffpeak,
		"peak_share":    b.PeakShare,
		"cache_hit":     b.CacheHit,
		"output_ratio":  b.OutputRatio,
		"cache_divisor": b.CacheDivisor,
		// 标定基准四档（2026-12-11 起为四版包）：前端按商品备注选其中一个，
		// 与后端 app.PlanBaseUnitForProduct 同源。谷价版（备注含「谷价版」）
		// 用 plan_base_unit_valley——0.10280，正好是全峰版的一半。
		"plan_base_unit":               b.PlanBaseUnit,
		"plan_base_unit_balanced":      b.PlanBaseUnitBalanced,
		"plan_base_unit_balanced_lite": b.PlanBaseUnitBalancedLite,
		"plan_base_unit_valley":        b.PlanBaseUnitValley,
	}
}

// PlanTierDiscount 某档位的商品折扣（售价相对按量付费的倍数）
//
// ## 为什么这个系数必须落到后端（2026-12-06）
//
// 它原先只存在于 static/js/plan-pricing.js 的 TIER_DISCOUNT 常量里。
// 后果是「展示」与「发货」两套逻辑：
//
//	前端：售价 ÷（按量单价 × 折扣）= 页面告诉用户的应得额度
//	后端：只存 token_limit 这个数，完全不知道折扣
//
// 于是改价或改折扣时，后端没有任何机制能发现「商品额度与当前价不符」。
// 2026-12-06 的 25% 少给事故就是这么来的——没人算过，也没人发现。
//
// 现在把它导出到后端，至少让一致性测试（planpricing_consistency_test.go）
// 能拿它反算每个商品该给多少量，从而在改价后立刻发现漂移。
//
// ## 取值依据
//
// 初级 0.70、中/高/最高 0.60。这是**产品定价决策**，不是上游成本，
// 因此保持与前端原值一致，不擅自改数字。
// 未知档位按 0.60（与前端 discountFor 的兜底一致）。
func PlanTierDiscount(tierMask int) float64 {
	switch tierMask {
	case 1: // 初级
		return 0.70
	case 2, 4, 8: // 中级 / 高级 / 最高
		return 0.60
	}
	return 0.60
}
