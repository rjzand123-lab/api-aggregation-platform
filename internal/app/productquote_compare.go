// 额度包对比所需的原始价格（2026-12-11）。
//
// 普通报价只下发一个「折算后的每百万 token 单价」，那不足以做用户自选
// 命中率的对比：命中率一变，缓存/未命中/输出三项的权重就变，必须保留
// 三项原始费率。本文件把「该商品档位的按量三项费率 + 跨档倍数」与
// 「DeepSeek 官方参考三项费率」放在一起，前端只做乘除，不再持有价格。
//
// ## 时间口径
//
//	全峰包：套餐、本站按量、官方三方都按高峰价；
//	均衡包：三方都按「高峰 50% + 谷价 50%」；
//	谷价包：三方都按全谷价（谷价版只能用谷时，见 userproducts.go 的按版本比价说明）。
//
// 对比页不是实际账单模拟器：均衡包用户若峰时用得少，谷时占比会更高；
// 谷价包用户则**只能**在谷时用。页面必须写明这是「峰谷各半」或「全谷时」
// 的假设，不能声称是其真实账单。
//
// ## 谷价版的比价口径为什么必须是「全谷价」而不是「峰谷各半」（重要）
//
// 对比的双方是「买谷价版」与「不买包、同样用法走按量」。用户的用法是
// 固定的：他接受的主要是能在谷时跑的活（否则他不会考虑谷价版，也享受
// 不到它的便宜）。同一种用法下：
//
//	买包   → 额度按谷价标定（谷价 = 峰价 ÷ 2，所以同价给全峰版 2 倍）
//	不买包 → 按量付费在谷时本来就按谷价计费
//
// 两边用同一套谷价，「省多少」才是真实可比的。若拿「峰谷各半」去比，
// 按量侧会被峰价那一半拉高——多算了用户根本不承担的峰时成本，省 x%
// 就虚高了；若拿「全峰价」去比则更离谱，等于给用户编造了一个他完全不
// 能采纳的贵方案。
//
// 与均衡版的本质区别：均衡版那半「峰」是**假设用户会用掉**的（他能
// 在峰时用，只是被限制用量，所以按量侧按「峰谷各半」估他一半的用量）；
// 谷价版那半「峰」是**他根本用不了**的（峰时一分额度都扣不了，见
// usergrant 的 PeakCapped）。把谷价包按峰谷各半估，等于给不存在的峰时
// 用量计费，虚高的还是按量侧——省 x% 只会在纸面上更好看，而用户一旦
// 按「省 x%」的假设把活挪到峰时试跑，立刻撞上额度扣不动。
//
// 因此口径必须由**包的可用时段**决定（UnitAt 的 version 参数），不能由
// 用户真实账单决定——账单是未知数，包能用什么时候是发行时已定的。
package app

// OfficialReferenceModel 官方参考价对应的模型。
//
// 只用于「官方 API 同样的钱能买多少」的参照，不代表每个档位都路由到
// 官方。官方源只存在于最高档；其它档位的官方数字是同一价格尺度的模拟。
const OfficialReferenceModel = "deepseek-flash"

// OfficialCNYPerUSD 官方美元价折算人民币的核算汇率。
//
// 2026-12-11 需求方指定沿用 6.6721。它不是实时汇率，页面必须标「核算
// 汇率」，否则用户会拿当天银行牌价来对。
const OfficialCNYPerUSD = 6.6721

// officialUSDPerMillion 官方刊例价（美元/百万 token）：命中/未命中/输出。
var officialUSDPerMillion = [3]float64{0.006, 0.30, 1.20}

// ComparePriceSet 一组峰/谷三项费率（元/百万 token）。
type ComparePriceSet struct {
	PeakInput  float64 `json:"peak_input"`
	PeakCached float64 `json:"peak_cached"`
	PeakOutput float64 `json:"peak_output"`
	OffInput   float64 `json:"off_input"`
	OffCached  float64 `json:"off_cached"`
	OffOutput  float64 `json:"off_output"`
	HasOffpeak bool    `json:"has_offpeak"`
	Model      string  `json:"model"`
	// CrossFactor 主对比使用的跨档倍数，恒为 1：同档标准按量价。
	CrossFactor float64 `json:"cross_factor"`
	// YourCrossFactor 当前买家实际的跨档倍数；1 表示无需跨档。
	YourCrossFactor float64 `json:"your_cross_factor"`
	// TierPct 该档位按量付费百分比（相对官方挂牌价，后台可改）。
	// 弹窗据此说明「折扣由管理员后台变量控制」，并让用户看到当前生效值。
	TierPct float64 `json:"tier_pct"`
}

// OfficialComparePriceSet 官方参考价（无跨档倍数）。
func OfficialComparePriceSet() ComparePriceSet {
	p := ComparePriceSet{
		Model:       OfficialReferenceModel,
		HasOffpeak:  true,
		CrossFactor: 1,
	}
	p.PeakCached = officialUSDPerMillion[0] * OfficialCNYPerUSD
	p.PeakInput = officialUSDPerMillion[1] * OfficialCNYPerUSD
	p.PeakOutput = officialUSDPerMillion[2] * OfficialCNYPerUSD
	// DeepSeek 谷价为峰价一半。
	p.OffCached = p.PeakCached / 2
	p.OffInput = p.PeakInput / 2
	p.OffOutput = p.PeakOutput / 2
	return p
}

// PaygComparePriceSet 某商品档位当前用户的按量三项费率。
//
// 选取规则与 tierPeakUnitPrice 完全一致：该档位启用源上、按高峰价与
// 标定结构折算后最贵的模型。取最贵是为了不低估用户走按量的支出。
// 跨档倍数按当前用户档位计算；买包本身不加价，这个倍数只作用于按量。
func (a *App) PaygComparePriceSet(productTier, userTier int) (ComparePriceSet, bool) {
	pr := a.tierPeakRule(productTier)
	if pr == nil {
		return ComparePriceSet{}, false
	}
	peakIn, peakCache, peakOut := pr.PeakInput, pr.PeakCached, pr.PeakOutput
	offIn, offCache, offOut := pr.OffpeakInput, pr.OffpeakCached, pr.OffpeakOutput
	if !pr.HasOffpeak {
		peakIn, peakCache, peakOut = pr.Input, pr.Cached, pr.Output
		offIn, offCache, offOut = peakIn, peakCache, peakOut
	}
	// 2026-12-16：挂牌价存官方原价，按量实扣还要乘档位百分比。
	// 对比价必须同源，否则页面显示「按量价」是官方原价、实扣却是折后价，
	// 用户看到的「买包省多少」会偏小。取不到百分比时按 1（原价）不编造。
	if pct := a.PaygTierPct(productTier); pct > 0 && pct <= 1 {
		peakIn, peakCache, peakOut = peakIn*pct, peakCache*pct, peakOut*pct
		offIn, offCache, offOut = offIn*pct, offCache*pct, offOut*pct
	}
	out := ComparePriceSet{
		PeakInput:       peakIn,
		PeakCached:      peakCache,
		PeakOutput:      peakOut,
		OffInput:        offIn,
		OffCached:       offCache,
		OffOutput:       offOut,
		HasOffpeak:      pr.HasOffpeak,
		Model:           pr.Model,
		CrossFactor:     1,
		YourCrossFactor: CrossTierFactor(userTier, productTier),
		TierPct:         a.PaygTierPct(productTier),
	}
	if out.YourCrossFactor <= 0 {
		out.YourCrossFactor = 1
	}
	return out, true
}

// UnitAt 给定命中/输出占比与版本，返回按量每百万 token 的价格。
//
// hit/out 都是占全部 token 的比例，miss = 1-hit-out，三者互斥。
// version 是 PlanVersionOf 的返回值：
//
//	"100" 全峰版 → 全部按高峰价
//	"50"  均衡版 → 峰谷各半（峰价与谷价取平均）
//	"0"   谷价版 → 全部按谷价
//
// 峰谷取哪一档由**包的可用时段**决定，不取决于真实账单：
// 比如谷价包在高峰一分额度都不能用，它的可比对象（不买包走按量）
// 就必须假设「同样的用法全部发生在谷时」，否则两种口径比的不是
// 同一种用量模式（详见 userproducts.go 的按版本比价注释）。
// 若该模型没有配谷价，峰谷字段相同，结果自然仍是全天同价。
func (p ComparePriceSet) UnitAt(hit, out float64, version string) float64 {
	miss := 1 - hit - out
	if miss < 0 {
		miss = 0
	}
	peakInput, peakCached, peakOutput := p.PeakInput, p.PeakCached, p.PeakOutput
	offInput, offCached, offOutput := p.OffInput, p.OffCached, p.OffOutput
	switch version {
	case PlanVersionValley:
		peakInput, peakCached, peakOutput = offInput, offCached, offOutput
	case PlanVersionBalanced:
		peakInput = (peakInput + offInput) / 2
		peakCached = (peakCached + offCached) / 2
		peakOutput = (peakOutput + offOutput) / 2
	}
	return p.CrossFactor * (hit*peakCached + miss*peakInput + out*peakOutput)
}
