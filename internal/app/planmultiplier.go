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
//	锚模型官方峰价 1.60 / 6.40 / 0.032  → **本文件的分母**（2026-12-10 起）
//	price_rules 按量挂牌价                → 分子（余额通道按它计价）
//	包内额度标定基准 PlanBaseUnit          → 售价 ÷ 它 = 应得额度
//
// ## 为什么倍率不落库
//
// 从 price_rules 现算，改价自动生效。落库就必然出现「库里一份、改价后
// 又一份」的漂移——plan-pricing.js 那套前后端两套价就是这么来的。
package app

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
// 历史上这里有三个包级变量 PlanPriceHit/Miss/Out，在进程启动时算一次。
// 2026-12-11 参数可配化后它们已删除：包级初始化读不到 App/DB，改了设置
// 也不会刷新。分母统一由 anchorBlendedPrice() 现算（参数快照有 5 秒缓存，
// 不会每请求查库）。

// PlanPeakCacheShare 锚模型缓存命中价 ÷ 未命中价（0.032/1.60 = 0.02）
//
// 单独提出来是因为 1.60*0.02 写成字面量 0.032 会让「这个数从哪来」
// 无从追溯；写成比例，改锚模型价时只需改一处。
const PlanPeakCacheShare = 0.032 / 1.60

// anchorBlendedPrice 锚模型的峰谷加权挂牌价
//
// 与 priceRuleNoCache 内部对任意模型做的事完全一致：取峰价与谷价，
// 按 planPeakShare()（真实峰时占比，约 20.8%）加权。
//
// ## 2026-12-10 峰价改为官方八折后的分母
//
// 峰价从 1.28/5.12/0.0256 修正为 1.60/6.40/0.032（官方 × 6.6721 × 0.8），
// 谷价 0.80/3.20/0.016 不变。加权后：
//
//	命中   0.032×w + 0.016×(1−w) = 0.019333
//	未命中 1.60 ×w + 0.80 ×(1−w) = 0.966667
//	输出   6.40 ×w + 3.20 ×(1−w) = 3.866667
//
// 用包级变量初始化而不是每次调用现算：分母在整个进程生命周期内只取决于
// 峰时占比这一个常量，每请求重算一次纯属浪费；若将来峰时占比改为可热调，
// 这里要改成函数并在配置变更时刷新（届时 CrossModelMultiplier 已经是
// 热路径，必须注意）。
func anchorBlendedPrice() PriceRule {
	return anchorBlendedWith(planParams(), planPeakShare())
}

// anchorBlendedPrice App 方法：用该实例的参数快照与峰时权重
func (a *App) anchorBlendedPrice() PriceRule {
	if a == nil {
		return anchorBlendedPrice()
	}
	return anchorBlendedWith(a.PlanParams(), a.peakShare())
}

// anchorBlendedWith 按给定参数与峰时占比合成锚模型代表价（纯函数）
func anchorBlendedWith(p PlanParams, w float64) PriceRule {
	// 2026-12-11：六个价从后台「运行时参数」读，空设置回落出厂值。
	// 不要再写字面量——那会让后台改了不生效，且两处各一份必然漂移。
	return PriceRule{
		Input:  blendPeakOffpeak(p.AnchorPeakInput, p.AnchorOffpeakInput, w),
		Output: blendPeakOffpeak(p.AnchorPeakOutput, p.AnchorOffpeakOutput, w),
		Cached: blendPeakOffpeak(p.AnchorPeakCached, p.AnchorOffpeakCached, w),
	}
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
	// 分母现算（参数快照带 5 秒缓存）：锚价与峰时占比都可在后台改，
	// 不能再用进程启动时算一次的包级变量。
	den := a.anchorBlendedPrice()
	return partMultiplier(pr.Cached, den.Cached),
		partMultiplier(pr.Input, den.Input),
		partMultiplier(pr.Output, den.Output)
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
