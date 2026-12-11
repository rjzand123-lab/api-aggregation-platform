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
//	均衡包：三方都按「高峰 50% + 谷价 50%」。
//
// 对比页不是实际账单模拟器：均衡包用户若峰时用得少，谷时占比会更高，
// 页面必须写明这是「峰谷各半」的假设，不能声称是其真实账单。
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
	}
	if out.YourCrossFactor <= 0 {
		out.YourCrossFactor = 1
	}
	return out, true
}

// UnitAt 给定命中/输出占比与版本，返回按量每百万 token 的价格。
//
// hit/out 都是占全部 token 的比例，miss = 1-hit-out，三者互斥。
// balanced=true 时峰谷各半；若该模型没有谷价，峰谷字段相同，结果自然
// 仍是全天同价，不需要单独分支。
func (p ComparePriceSet) UnitAt(hit, out float64, balanced bool) float64 {
	miss := 1 - hit - out
	if miss < 0 {
		miss = 0
	}
	peakInput, peakCached, peakOutput := p.PeakInput, p.PeakCached, p.PeakOutput
	offInput, offCached, offOutput := p.OffInput, p.OffCached, p.OffOutput
	if balanced {
		peakInput = (peakInput + offInput) / 2
		peakCached = (peakCached + offCached) / 2
		peakOutput = (peakOutput + offOutput) / 2
	}
	return p.CrossFactor * (hit*peakCached + miss*peakInput + out*peakOutput)
}
