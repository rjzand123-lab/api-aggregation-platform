// 峰谷时段的**真实占比**：把「按量付费单价」折算成单一时段权重用（2026-12-06）。
//
// ## 为什么不能各取一半
//
// 旧实现（productquote_payg.go、static/js/plan-pricing.js）把峰价与谷价
// 简单平均，隐含假设「一天里高峰占 50%」。真实峰时由 billing.go 的
// billingPeakHours 定义：
//
//	工作日 09:00-12:00 + 14:00-18:00 = 7 小时/天
//	周末全天空闲（billing.go:107-108）
//	法定节假日全天空闲（billing.go:110）
//
// 一周 = 5×7 = 35 小时高峰 / 168 小时 = **20.83%**，不是 50%。
// 简单平均把峰权重放大 140%，Flash 单价因此高估 15.6%、mimo 系高估 140%，
// 「买包省 X%」被系统性夸大。
//
// ## 为什么是常量而不是查配置
//
// 峰时时段（billingPeakHours）与「周末全闲」是代码常量，没有对应的
// settings 项可读；节假日表虽然有（billing_holidays），但它是**个别日期**
// 的例外，对「全年平均峰占比」的影响取决于当年放几天假，不该由报价页
// 去猜。这里给出**结构性占比**（只由每周固定时段决定），并在注释里写明
// 节假日会让真实峰占比更低——即本常量是**上限**，方向安全（报价偏高
// 于实际，不会让用户以为买包比实际更划算）。
//
// 若将来峰时时段改成可配置，改 billingPeakHours 后这里要同步重算；
// 测试 TestPlanPeakShareMatchesPeakHours 会盯住这个一致性。
package app

// planPeakShareFallback 无法从 billingPeakHours 推出占比时的兜底
//
// 取 0 而不是 0.5：时段表被清空（或算不出）时，宁可把报价按「全谷价」
// 算——那是最低可能的挂牌价，用户看到的「省多少」会偏保守。
const planPeakShareFallback = 0.0

// planPeakShare 每百万原始 token 中「按峰价计」的比例
//
// 由 billingPeakHours 实际算出，不写死数字：时段表是唯一事实来源，
// 两处各写一份迟早漂移（旧实现正是把 50% 写死在前端与后端各一份）。
func planPeakShare() float64 {
	peakHours := 0
	for _, r := range billingPeakHours {
		d := r[1] - r[0]
		if d > 0 {
			peakHours += d
		}
	}
	if peakHours <= 0 || peakHours > 24 {
		return planPeakShareFallback
	}
	// 每周 5 个工作日，每天 24 小时；周末全天空闲
	return float64(5*peakHours) / (7 * 24)
}

// blendPeakOffpeak 按峰时占比把峰价与谷价合成一个代表价
//
// share 会被夹到 [0,1]：脏值不得让单价变成负数或超过峰价。
func blendPeakOffpeak(peak, offpeak, share float64) float64 {
	if share <= 0 {
		return offpeak
	}
	if share >= 1 {
		return peak
	}
	return share*peak + (1-share)*offpeak
}
