// 定价换算参数的**唯一下发点**（2026-12-06）。
//
// 详细决策记录已移入知识库与提交说明。
package app

// PlanPricingBasis 定价换算的基准参数（下发给前端 plan-pricing.js）
//
// 详细决策记录已移入知识库与提交说明。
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
	// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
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
// 详细决策记录已移入知识库与提交说明。
