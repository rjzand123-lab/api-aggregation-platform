// 跨模型分项倍率：包内调用非锚模型时，三项额度各自该放大多少倍（2026-12-06）。
//
// ## 分母为什么是 Plan 分项售价
//
// 包是按 0.398 元/百万原始 token（90% 命中）卖出去的。折算分母若用官方价，
// 锚模型算出来的倍率就不等于 1，包内额度会与售价脱钩；用 Plan 售价当分母，
// 锚模型天然 1:1，其他模型按真实价差放大——口径自洽。
//
// 三个价必须分清（见 docs/token-plan/跨模型折算规则.md）：
//
//	Plan 分项售价 0.05 / 2.60 / 8.80  → **本文件的分母**
//	price_rules 按量挂牌价            → 分子（余额通道按它计价）
//	DeepSeek 官方价                   → 不参与本平台任何计算
//
// ## 为什么倍率不落库
//
// 从 price_rules 现算，改价自动生效。落库就必然出现「库里一份、改价后
// 又一份」的漂移——plan-pricing.js 那套前后端两套价就是这么来的。
package app

const (
	// PlanPriceHit 缓存命中输入的 Plan 分项售价（元/百万 token）
	//
	// 这是**包内额度的售价**，不是按量挂牌价：后者是 pr.Cached
	// （当前 deepseek-flash 为 0.0256），两者差约 2 倍，混用会让倍率整体偏小。
	PlanPriceHit = 0.05
	// PlanPriceMiss 缓存未命中输入的 Plan 分项售价（元/百万 token）
	PlanPriceMiss = 2.60
	// PlanPriceOut 输出的 Plan 分项售价（元/百万 token）
	PlanPriceOut = 8.80
)

// PlanBaseUnit 包的基准单价（元/百万原始 token）
//
// 推导：0.05*0.90 + 2.60*0.085 + 8.80*0.015 = 0.045 + 0.221 + 0.132 = 0.398
// 即每百万原始 token 按 90% 命中 / 8.5% 未命中 / 1.5% 输出拆分。
//
// 它是商品 token_limit 的标定基准（售价 ÷ 本值 = 应得额度），与上面三个
// 分母同源：改其中任何一个都必须同时改另一个，否则商品额度与扣减口径脱钩。
const PlanBaseUnit = 0.398

// CrossModelMultiplier 本次请求的三项分项倍率
//
// 参数 model 是**实际使用的模型名**，sourceID 用于按源取挂牌价：同一模型名
// 在不同源上可能配了不同价，按源取才与余额通道计价同源。
//
// ## 锚模型为什么直接返回 1 而不做除法
//
// 锚模型是整套体系的地基，它的倍率必须恒等于 1。若走除法，任何人改了
// deepseek-flash 的挂牌价（哪怕是修错字）包内额度就会整体漂移。这条特判
// 让「改价」不可能影响锚模型，代价只是一个 if。
//
// ## 为什么用 canon 归并而不是严格相等（2026-12-06 主代理纠正）
//
// 项目里 BillingModelCanonical 会把一批 DeepSeek 别名归并到 deepseek-flash
// （deepseek-v4-flash、deepseek-v4.1-flash-sg、deepseek-ai/DeepSeek-V4-Flash-0731
// 等）。这些别名指向**同一个上游模型、库里同一份挂牌价**，是同一件东西。
//
// 若用严格相等，会出现「同一个模型换个别名额度消耗速度差一倍」：
//
//	deepseek-flash      → 1:1
//	deepseek-v4-flash   → 0.51/0.49/0.58（机械除法的结果）
//
// 用户完全无法理解，属客诉级口径不一致。所以锚模型判定必须与
// 「这份价属于哪个模型」用同一套归并规则，即 BillingModelCanonical。
//
// 注意 docs/token-plan/跨模型折算规则.md 第二节那张表是按挂牌价机械
// 除以 Plan 售价算的，它没有考虑 canon 归并——表里 v4-flash 的 0.51/0.49/0.58
// 是那张表的产物，不是本函数的口径（该表已由主代理同步修正）。
//
// ## 读不到价格为什么返回 1:1
//
// 宁可 1:1 也不少收/多收：读不到价说明配置缺失，此时按锚模型口径扣，至少
// 不会把用户额度算错；若猜一个倍率，任何猜测都会变成真实的资损或客诉
// （文档也明确「不得在折算层加钳制」）。a 为 nil 时同样走这条路。
func CrossModelMultiplier(a *App, sourceID int, model string) (hit, miss, out float64) {
	// 归并后再判，理由见函数头「为什么用 canon 归并而不是严格相等」
	if BillingModelCanonical(model) == canonFlash {
		return 1, 1, 1
	}
	pr := a.priceRuleNoCache(sourceID, model)
	if pr == nil {
		return 1, 1, 1
	}
	// 字段对应关系最容易搞反，逐行写清楚：
	//
	//	pr.Cached 缓存命中输入价 → ÷ PlanPriceHit
	//	pr.Input  缓存未命中输入价 → ÷ PlanPriceMiss
	//	pr.Output 输出价          → ÷ PlanPriceOut
	//
	// priceRuleNoCache 已做过峰谷加权，这里拿到的就是最终代表价，
	// 不要再取 Peak*/Offpeak* 那套原始字段（会漏掉谷价，把倍率算高一截）。
	return partMultiplier(pr.Cached, PlanPriceHit),
		partMultiplier(pr.Input, PlanPriceMiss),
		partMultiplier(pr.Output, PlanPriceOut)
}

// partMultiplier 单个分项的倍率（4 位小数）
//
// 单项挂牌价 <= 0 时回落 1 而不是 0：price_rules 的列默认值就是 0，含义是
// 「这一项没配价」。若照算，倍率 0 会让该分项**永不扣额度**（缓存命中无限
// 白送），那是最糟的出错方向。回落 1 与锚模型同价，既不少收也不多收。
//
// 舍入到 4 位：倍率直接乘在 token 上，浮点尾差会让「同一次用量记出两种数」
// 变得难查；4 位对百万级 token 的误差 < 0.001 token，可忽略。
func partMultiplier(price, base float64) float64 {
	if price <= 0 || base <= 0 {
		return 1
	}
	return roundTo(price/base, 4)
}
