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
// ## 额度单位就是原始 token（2026-12-07 定稿）
//
// 曾经额度用「计费 token」（未命中输入 + 输出 + 缓存/10），于是同一份用量
// 有两个数、差 6 倍。需求方定稿：额度是**总数**，缓存命中/未命中/输出
// 一视同仁累加。所以现在「额度 token = 原始 token = prompt + completion」，
// 两个数合一，下面的换算倍数恒为 1。
//
// 那 93/6/1 的比例去哪了？只留在 PlanBaseUnit —— 它回答的是「10 元的包
// 上游成本多少、该给多少 token」，属**做包的成本估算**，不参与扣减。
package app

// planEstimateCacheHit 估算用的缓存命中率（2026-12-07 需求方改为 92%）
//
// ## 为什么从 93% 降到 92%（需求方原话）
//
// 「缓存命中稍微降低一点，未命中依旧是那个比例，输出按 1% 计算」。
//
// 93/6/1 的坑是它根本不等于 100%（0.93+0.06+0.01=1.00 恰好成立，
// 但改任何一个数都会破坏它）。这次定稿为 92/7/1，三项仍然互斥求和为 1，
// 未命中由 6% 升到 7%——即「命中掉一个点，全部由未命中接住，输出不动」。
//
// 效果：包的额度整体下调 7.7%（同价少给 7.7% 的量），因为未命中单价
// （1.60）是命中价（0.032）的 50 倍，命中率每降一个点，成本涨得比
// 线性多。这是给「输出占比异常的用户」留出的安全垫。
//
// 注意：这个值同时决定**商品额度标定**（PlanBaseUnit 的推导）与
// **展示换算**（PlanRawTokenEstimate），两处必须同源——只改一处会出现
// 「页面按 92% 说能跑 X，实际扣减按 93% 算」，用户复算对不上。
const planEstimateCacheHit = 0.92

// PlanEstimateCacheHit 估算命中率（导出给展示层用）
//
// 导出而不是让 httpsrv 再写一遍 0.90：两处各写一份时，改了这里忘了那里，
// 页面显示的「按 90% 命中估算」就会与实际算额度用的命中率不一致——
// 用户按页面说明自己复算，会算出不同的结果。
func PlanEstimateCacheHit() float64 { return planParams().CacheHit }

// planEstimateOutputRatio 输出占输入的比例（2026-12-06 需求方改为 1%）
//
// 旧值 0.0055 来自早期实测（2.99M / 539.6M）。需求方按当前用户画像
// 重新给定为 1%——输出单价最高（5.12 元/百万），这个比例对成本影响
// 最大，低估它会系统性低估成本。
//
// 用固定常数而不是每次查库：这只是展示与标定用的估算，查库换来的精度
// 对用户没有意义，而多一次查询会让商品页变慢。
const planEstimateOutputRatio = 0.01

// PlanEstimateOutputRatio 估算输出占比（导出给对比页说明标定口径）。
func PlanEstimateOutputRatio() float64 { return planParams().OutputRatio }

// planMissRatio 未命中输入在原始用量里的占比 —— 全仓唯一实现
//
// ## 为什么必须单独成函数（2026-12-07 审查 #2/#12）
//
// 「未命中 = 1 - 命中率 - 输出占比」加上「负数按 0」这条式子原本抄了四份
// （本文件的 PlanRawTokenEstimate / unitFromPriceRule / planBillPerRaw 与
// planpricing_unit.go 的 PlanBaselineUnitPrice）。这类钳负一旦有一份漏了，
// 报价页与商品标定的分母就不同源，用户复算对不上。
//
// ## 为什么不能用 (1-命中率) 代替
//
// 那样会把输出那一份重复算进未命中，成本虚高：输出占比 0.55% 时误差仅 0.5%
// （早期没人发现），提到 1% 后已影响额度标定。
//
// 命中率 + 输出占比理论上不会超过 1；超过说明有人把两个常量调错了方向，
// 此时未命中按 0（宁可少算未命中，也不产生负占比让后面的除法炸掉）。
func planMissRatio() float64 {
	p := planParams()
	miss := 1 - p.CacheHit - p.OutputRatio
	if miss < 0 {
		return 0
	}
	return miss
}

// PlanRawTokenEstimate 额度 token 折算成原始 token 的倍数
//
// ## 2026-12-07 起恒为 1
//
// 额度单位改回原始 token（缓存不打折，见 billing_tokens.go 的
// tokenPlanCacheDivisor），所以「1 额度 token = 1 原始 token」。
//
// 历史：2026-12-06 时额度用计费 token，这个倍数是 1/0.163 ≈ 6.14，
// 页面要额外告诉用户「卡上 1952 万实际能跑 1.198 亿」。现在不需要了——
// 卡上的数就是能用的数，这本身就是需求方要的「数据要真实」。
//
// 保留函数是因为它是展示层契约的一部分（商品页要显示换算依据），
// 且将来若重新引入折算，这里是唯一的倍数定义点。
func PlanRawTokenEstimate() float64 { return 1 }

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
	// 未命中必须独立算（1-命中-输出），不能用 (1-命中)：后者把输出那份
	// 重复计入未命中。占比与钳负统一由 planMissRatio 给出，与
	// PlanBaselineUnitPrice、planBillPerRaw、PlanRawTokenEstimate 同源。
	p := planParams()
	miss := planMissRatio()
	raw := miss*input +
		p.CacheHit*cached +
		p.OutputRatio*output
	return raw / p.BillPerRaw
}

// planBillPerRaw 每百万原始 token 折算的额度 token（百万）
//
// ## 2026-12-07 起恒为 1
//
// 额度单位就是原始 token（缓存不打折），所以每 1 原始 token 折 1 额度 token。
// 这个值是 unitFromPriceRule 的分母：「元/百万原始 token」的成本除它，
// 得到「元/百万额度 token」的单价——分母为 1 时两者相等，正是应有之义。
//
// 历史：曾是 0.06 + 0.01 + 0.93/10 = 0.163。它让 unitFromPriceRule 把
// 成本换算成「每百万计费 token」，于是同样的 10 元被标成 1952 万而不是
// 1.198 亿——数字看着小，用户拿官方账单对不上。
func planBillPerRaw() float64 { return planParams().BillPerRaw }
