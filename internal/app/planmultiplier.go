// 跨模型分项倍率：包内调用非锚模型时，三项额度各自该放大多少倍（2026-12-06）。
//
// ## 2026-12-06 口径重定：分母从「Plan 虚拟售价」改为「锚模型官方峰价」
//
// 旧口径的分母是 0.05 / 2.60 / 8.80 —— 那是**虚拟标价**，与官方挂牌价无关。
// 用它当分母有两个后果：
//
//	① 锚模型倍率算出来是 1.28/0.05 = 25.6，不是 1，只能靠「锚模型特判 return 1」
//	   把地基钉住。特判本身没错，但它掩盖了「分母不是真实价」这个事实。
//	② 商品按 0.398 元/百万标定，而官方谷价加权成本只有 0.1029、峰价 0.1646。
//	   用户拿包与官方价一比就发现「只有官方能买到的 26%」，客诉级偏差。
//
// 现口径：分母 = 锚模型（deepseek-flash）的官方挂牌价，取**峰价**——
// 峰价是成本上限，按它做分母，锚模型倍率天然 1.0，不需要特判；
// 其它模型倍率 = 该模型价 ÷ 锚模型价，用户能直接按官方价验证。
//
// 三个价必须分清（见 docs/token-plan/跨模型折算规则.md）：
//
//	锚模型官方峰价 1.28 / 5.12 / 0.0256  → **本文件的分母**
//	price_rules 按量挂牌价                → 分子（余额通道按它计价）
//	包内额度标定基准 PlanBaseUnit          → 售价 ÷ 它 = 应得额度
//
// ## 为什么倍率不落库
//
// 从 price_rules 现算，改价自动生效。落库就必然出现「库里一份、改价后
// 又一份」的漂移——plan-pricing.js 那套前后端两套价就是这么来的。
package app

import "strings"

// 跨模型倍率的分母：锚模型的**峰谷加权**挂牌价（元/百万 token）
//
// ## 2026-12-07 修正：分子分母必须同口径
//
// 分子来自 priceRuleNoCache，它内部已按 planPeakShare() 做过峰谷加权
// （见 productquote_payg.go）。而这里的常量原本是纯**峰价** 1.28/5.12/0.0256。
//
// 后果：锚模型自己走除法算出来是 0.703，不是 1，只能靠 CrossModelMultiplier
// 开头的「锚模型特判 return 1」把地基钉住。特判掩盖了这个不一致，并且让
// **所有其他模型的倍率整体偏大 1/0.703 ≈ 1.42 倍**——用户用包调别的模型，
// 额度消耗比应有速度快 42%。
//
// 现在分母改为「峰价与谷价按真实峰时占比加权」，与分子完全同源：
// 锚模型自己算出来恰好 1.0，特判变成纯保险（防改价误伤），不再是遮羞布。
//
// 之所以仍保留特判：任何人改了 deepseek-flash 的挂牌价（哪怕修错字），
// 包内额度就会整体漂移；特判让「改价」不可能影响锚模型，代价只是一个 if。
var (
	// PlanPriceHit 缓存命中输入的分母
	PlanPriceHit = anchorBlendedPrice().Cached
	// PlanPriceMiss 缓存未命中输入的分母
	PlanPriceMiss = anchorBlendedPrice().Input
	// PlanPriceOut 输出的分母
	PlanPriceOut = anchorBlendedPrice().Output
)

// PlanPeakCacheShare 锚模型缓存命中价 ÷ 未命中价（0.0256/1.28 = 0.02）
//
// 单独提出来是因为 1.28*0.02 写成字面量 0.0256 会让「这个数从哪来」
// 无从追溯；写成比例，改锚模型价时只需改一处。
const PlanPeakCacheShare = 0.0256 / 1.28

// anchorBlendedPrice 锚模型的峰谷加权挂牌价
//
// 与 priceRuleNoCache 内部对任意模型做的事完全一致：取峰价与谷价，
// 按 planPeakShare()（真实峰时占比，约 20.8%）加权。
//
// 用包级变量初始化而不是每次调用现算：分母在整个进程生命周期内只取决于
// 峰时占比这一个常量，每请求重算一次纯属浪费；若将来峰时占比改为可热调，
// 这里要改成函数并在配置变更时刷新（届时 CrossModelMultiplier 已经是
// 热路径，必须注意）。
func anchorBlendedPrice() PriceRule {
	w := planPeakShare()
	return PriceRule{
		Input:  blendPeakOffpeak(1.28, 0.80, w),
		Output: blendPeakOffpeak(5.12, 3.20, w),
		Cached: blendPeakOffpeak(0.0256, 0.0160, w),
	}
}

// PlanBaseUnit 包的基准单价（元/百万原始 token）
//
// ## 2026-12-07 从 0.1518 改为 0.1644（比例 93/6/1 → 92/7/1）
//
// 0.398 是按虚拟售价 0.05/2.60/8.80 加权的产物，与真实成本无关。
// 2026-12-06 曾改为官方**峰价**在「命中 93% / 未命中 6% / 输出 1%」下的
// 加权成本 0.1518；需求方随后要求「命中降一点、未命中按原比例、输出 1%」，
// 定稿为 92/7/1：
//
//	0.92*0.0256 + 0.07*1.28 + 0.01*5.12
//	= 0.023552 + 0.0896 + 0.0512 = 0.164352 → 取 4 位 0.1644
//
// 同一售价能给的额度随之少 7.7%（0.1518/0.1644 = 0.9231）。
//
// ## 三项占比之和必须是 100%（易错点）
//
// 上面的算法要求「命中 + 未命中 + 输出 = 100%」，即未命中是**独立的 7%**，
// 不能用 (1-命中)=8% 代替——那会把输出那 1% 重复算进未命中，成本虚高到
// 0.1772（差 7.8%），并导致三项占比之和变成 108%。
//
// 早期代码 PlanRawTokenEstimate 用的是 (1-hit)+out 的写法（该函数 2026-12-07
// 起恒返回 1，额度单位已是原始 token；这里只作历史说明），那是「输出额外
// 叠加」的旧口径；本基准必须用三项互斥的口径，两者不能混。
//
// 取峰价而不是谷价，是为了「即便用户全在峰时跑也不亏」——实际上游成本
// 远低于官方价（自有渠道 0.01 元/百万），所以这个基准留了很厚的安全垫。
//
// 它是商品 token_limit 的标定基准（售价 ÷ (本值 × 包倍率) = 应得额度）。
const PlanBaseUnit = 0.1644

// PlanBaseUnitBalanced 「峰谷各半版」的标定基准（元/百万原始 token）
//
// ## 为什么需要第二个基准（2026-12-08 需求方定稿）
//
// 需求方原话：「我们每个档位做个 50% 高峰包和 100% 高峰包」。
// 全峰版假设用户**全在高峰时段**跑（成本上限，方向安全）；均衡版假设
// 峰谷各半，同样的钱能给更多额度。
//
// 算法与 PlanBaseUnit 完全同构，只把三档单价换成峰谷均值：
//
//	(0.0256+0.0160)/2 × 92% + (1.28+0.80)/2 × 7% + (5.12+3.20)/2 × 1%
//	= 0.019136 + 0.0728 + 0.0416 = 0.133536 → 取 4 位 0.1335
//
// ## 它只影响「卖的时候给多少额度」，不影响任何扣减
//
// 扣减仍走 TokenPlanTokens（原始 token 总数），跨模型折算仍以
// PlanPriceHit/Miss/Out（峰谷加权）为分母。两版的差别只在商品入库时
// token_limit 用哪个基准算出来——也就是**同一个价，卡片上写多少**。
//
// ## 盈亏前提比全峰版更紧
//
// 均衡版的卖价 = 0.1335 × 倍率，比全峰版低 19%。用官方全谷价成本
// （0.1027）衡量，初级（0.0734）与中级（0.0868）会亏；用实测池子成本
// （0.0892）衡量，初级亏 22%、中级亏 3%。所以均衡版只给**高级/最高**
// 两档上架（见 docs/token-plan/产品规则总纲.md），初级/中级只有全峰版。
const PlanBaseUnitBalanced = 0.1335

// PlanBaseUnitBalancedLite 初级/中级「均衡版」的标定基准
//
// ## 为什么这两档要单独一个更保守的值（2026-12-08 需求方原话）
//
// 「b，因为初级的全是免费的上游，人一多就用的慢的要死」。
//
// 初级/中级档的源全是免费号池，没有付费容量兜底。若也给 +23% 的量，
// 免费池的并发会被这些包吃满，所有初级用户体验一起变慢——**卖出去的
// 额度变成了排队时间**。所以这两档的均衡版只多给 15%，把增量压在
// 免费池能承受的范围内。
//
// 取值：PlanBaseUnit ÷ 1.15 = 0.1644/1.15 = 0.142957 → 取 4 位 0.1430。
// 于是「同样售价，初级/中级均衡版 = 全峰版 × 1.15」，可直接验证。
const PlanBaseUnitBalancedLite = 0.1430

// planVersionBalanced 商品的备注里标记「峰谷各半版」时返回 true
//
// ## 为什么用备注判断而不是加一列
//
// 版本只影响「入库时 token_limit 按哪个基准算」，是一次性的标定参数，
// 不参与任何运行时判定（扣减、发货、退款全都不看它）。为它加一列要动
// products 表结构、后台表单、导入脚本、发货快照四处；而备注本来就存着
// 这行包的来源说明，写进去零成本。
//
// 代价是备注被改掉时判据会失效——所以测试（planpricing_consistency_test.go）
// 会按备注反算每个包的额度，改错了立刻报红，不会静默漂移。
func planVersionBalanced(remark string) bool {
	return strings.Contains(remark, "峰谷各半版")
}

// PlanBaseUnitByVersion 按版本与档位取标定基准
//
// 参数：
//   version 商品版本标记（"50" = 均衡版，其余 = 全峰版）
//   tierMask 档位掩码（1 初级 / 2 中级 / 4 高级 / 8 最高）
//
// ## 为什么版本与档位的对应必须收在一处
//
// 「均衡版在初级/中级用 lite 基准、在高级/最高用 0.1335」是一个产品决策。
// 让调用方自己 if 的话，后台换算器、商品导入脚本、发货回填三处各写一遍，
// 迟早有一处漏掉——那时的表现是「页面按 +15% 算、实际入库按 +23%」，
// 用户拿计算器一验就对不上，而这类偏差不会报任何错。
func PlanBaseUnitByVersion(version string, tierMask int) float64 {
	if version != "50" {
		return PlanBaseUnit
	}
	if tierMask == 1 || tierMask == 2 {
		return PlanBaseUnitBalancedLite
	}
	return PlanBaseUnitBalanced
}

// PlanBaseUnitForProduct 某个商品该用哪个标定基准
//
// 判据只看商品自己的备注（见 planVersionBalanced）。单独成函数是因为
// 测试与后台换算器都要用同一条判据——两处各写一遍时，会出现
// 「测试按均衡版校验、后台按全峰版算」这种两边都自洽、合起来错的情况。
func PlanBaseUnitForProduct(p *Product) float64 {
	if p == nil {
		return PlanBaseUnit
	}
	v := ""
	if planVersionBalanced(p.Remark) {
		v = "50"
	}
	return PlanBaseUnitByVersion(v, p.TierMask)
}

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

