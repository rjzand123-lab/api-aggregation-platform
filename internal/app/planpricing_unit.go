// 基准模型「元/百万计费 token」的折算（2026-12-06）。
//
// 与 productquote.go 的 unitFromPriceRule 是同一条算术，但那个函数吃的是
// 「已经折算成代表价」的三档费率，而这里吃的是**峰谷两套原始价 + 占比**。
// 分开两个函数而不是合并：unitFromPriceRule 被报价页与测试大量使用，
// 改它的签名会波及一大片；本函数只服务「把后端算好的数下发出去做交叉验证」。
package app

// PlanBaselineUnitPrice 基准模型折算成「元/百万计费 token」
//
// 步骤与 unitFromPriceRule 一致：
//
//	① 峰谷按 planPeakShare() 加权成代表价（不是各取一半）
//	② 每百万原始 token 成本 = 未命中输入×输入价 + 命中×缓存价 + 输出比×输出价
//	③ 除以「每百万原始 token 折多少计费 token」（planBillPerRaw）
//
// 返回 0 表示费率缺失，调用方不应展示。
func PlanBaselineUnitPrice(b PlanPricingBasis) float64 {
	w := b.PeakShare
	inp := blendPeakOffpeak(b.PeakInput, b.OffpeakInput, w)
	out := blendPeakOffpeak(b.PeakOutput, b.OffpeakOutput, w)
	cached := blendPeakOffpeak(b.PeakCached, b.OffpeakCached, w)
	if inp <= 0 && out <= 0 && cached <= 0 {
		return 0
	}
	// 复用同一套命中率/输出比常量，避免「下发一套、算钱另一套」。
	//
	// 未命中必须独立算（1-命中-输出），不能用 (1-命中)：
	// 后者把输出那份重复计入未命中，成本虚高。输出占比 0.55% 时误差
	// 只有 0.5%，看不出来；提到 1% 后误差已不可忽略（见 planEstimateOutputRatio）。
	miss := 1 - planEstimateCacheHit - planEstimateOutputRatio
	if miss < 0 {
		miss = 0
	}
	perRaw := miss*inp +
		planEstimateCacheHit*cached +
		planEstimateOutputRatio*out
	den := planBillPerRaw()
	if den <= 0 {
		return 0
	}
	return roundTo(perRaw/den, 4)
}
