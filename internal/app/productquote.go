// 商品报价的「可自证」字段：把用户自己会算的那笔账，直接算给他看。
//
// ## 为什么要做成数据而不是文案
//
// 需求方原话：「价格低了，额度少了别人就会觉得还不如用官方的呢……
// 除非我们给他们展现了，tokenplan 和按量付费两者其实是差不了多少，
// 甚至于 tokenplan 还便宜」。
//
// 文案会被怀疑，**数字不会**——尤其当用户把数字丢给任意 AI 复算，
// 结论仍然是「买包划算」时。所以这里输出的每个数都必须能被独立复现：
//
//	单价       = 售价 / 额度
//	按量付费单价 = 该档位 price_rules 换算后的单价 × 跨档倍率
//	省多少     = 1 - 包单价 / 按量付费单价
//
// 任何一项算错，用户一验就露馅，比不写更糟。
//
// ## 定价基准是「按量付费挂牌价」，不是成本
//
// 2026-12-05 曾按「成本」反推，算出包价必须比现价涨 3-8 倍、初级档
// 无论怎么定都比按量付费贵——结论完全错误。原因是把 price_rules 当成
// 成本，而它其实是**向用户的报价**（deepseek 系是官方价八折，
// 上游本身免费，所以毛利接近 100%）。
//
// 正确的约束只有一条：包单价 < 按量付费单价。用户会自己比这个数，
// 算完觉得划算才买；平台是否赚钱取决于上游成本，与这个比较无关。
// 定价取按量付费的 80%（用户省 20%），见 productquote_payg.go 的换算。
//
// ## 为什么给「原始 token 估算」
//
// 系统内部用「计费 token」（未命中输入 + 输出 + 缓存/10），但用户习惯
// 用原始 token 思考。只给计费 token，用户会以为「怎么比官方的少这么多」；
// 只给原始 token，又与扣费口径不符。两个都给，并注明换算依据。
package app

// planEstimateCacheHit 估算用的缓存命中率（需求方指定 90%）
//
// 这不是实测值（实测 94.2%），而是**保守估计**：命中率越低，
// 同样的额度能覆盖的原始 token 越少，对用户是「少报」，方向安全。
const planEstimateCacheHit = 0.90

// PlanEstimateCacheHit 估算命中率（导出给展示层用）
//
// 导出而不是让 httpsrv 再写一遍 0.90：两处各写一份时，改了这里忘了那里，
// 页面显示的「按 90% 命中估算」就会与实际算额度用的命中率不一致——
// 用户按页面说明自己复算，会算出不同的结果。
func PlanEstimateCacheHit() float64 { return planEstimateCacheHit }

// planEstimateOutputRatio 输出占输入的比例（实测 2.99M / 539.6M）
//
// 用固定常数而不是每次查库：这只是展示用的估算，查库换来的精度
// 对用户没有意义，而多一次查询会让商品页变慢。
const planEstimateOutputRatio = 0.0055

// PlanRawTokenEstimate 额度（计费 token）折算成原始 token 的倍数
//
// 推导（与 TokenPlanTokens 同口径）：
//
//	1 个原始 token 的构成 = 未命中 10% + 输出 0.55% + 缓存 90%
//	折算成计费 token     = 0.10 + 0.0055 + 0.90/10 = 0.1955
//	所以 1 计费 token 约等于 1/0.1955 ≈ 5.11 个原始 token
//
// 返回的是**倍数**（原始 token / 计费 token），调用方自己乘额度。
// 做成函数而不是常量：命中率将来若要按模型调，只改这一处。
func PlanRawTokenEstimate() float64 {
	perRaw := (1 - planEstimateCacheHit) + planEstimateOutputRatio + planEstimateCacheHit/10
	if perRaw <= 0 {
		return 1
	}
	return 1 / perRaw
}

// ProductUnitPrice 商品的单价（元 / 百万计费 token）
//
// 售价按用户档位调整过（见 productprice.go），所以单价也跟着变——
// 同一个包，初级用户买的单价高于高级用户，这正是跨档加价的体现。
func ProductUnitPrice(payFen int, tokenLimit int64) float64 {
	if tokenLimit <= 0 {
		return 0
	}
	return roundTo(float64(payFen)/100/(float64(tokenLimit)/1e6), 3)
}

// unitFromPriceRule 把「元/百万原始 token」的三档费率折成「元/百万计费 token」
//
// 抽出来是为了让测试能在不连库的情况下验证同一套算术：
// 报价页与商品标定必须用**同一个**公式，两处各写一遍迟早对不上。
func unitFromPriceRule(input, cached, output float64) float64 {
	raw := (1-planEstimateCacheHit)*input +
		planEstimateCacheHit*cached +
		planEstimateOutputRatio*output
	return raw / planBillPerRaw()
}


// planBillPerRaw 每百万原始 token 折算的计费 token（百万）
//
// 与 PlanRawTokenEstimate 互为倒数，但两处各算一次而不是互相调用：
// 一个返回「倍数」用于展示，一个返回「比率」用于算钱，
// 混用一次（比如把倍数当比率）就会让报价错 5 倍。
func planBillPerRaw() float64 {
	return (1 - planEstimateCacheHit) + planEstimateOutputRatio + planEstimateCacheHit/10
}
