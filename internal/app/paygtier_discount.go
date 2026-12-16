// 按量付费的档位折扣：档位越高，折扣越接近官方价（一分钱一分货）。
//
// 乘在这里而不是改 price_rules：档位是源的属性，一个系数覆盖该档全部模型，
// 且日志里 cost 仍是挂牌价原值，折扣只体现在实扣金额上，便于对账。
// 决策记录见提交说明与知识卡「商品定价与计费口径」。
package app

import "sync"

// paygTierDiscounts 四档按量付费折扣，**相对官方挂牌价**，下标 = 源档位
//
// 出厂值：初级 6 折 / 中级 7 折 / 高级 7.5 折 / 最高 8 折。
// 最高档必须留在 0.8 —— 官方八折是需求方定的**价格上限**，
// 再往上提会让「比官方便宜」这条对最高档失效（见 2026-12-16 讨论）。
var paygTierDiscounts = [4]float64{0.60, 0.70, 0.75, 0.80}

// priceRuleOfficialRatio 挂牌价相对官方价的比值。
//
// 2026-12-16 起 price_rules 存官方原价，故为 1.0；最终价 = 挂牌价 × 档位百分比。
// 若某模型挂牌价仍是八折价，需先改回官方原价，否则会少收 20%。
const priceRuleOfficialRatio = 1.0

var paygTierMu sync.RWMutex
var paygTierOverride = map[int]float64{}

// PaygTierDiscount 某档位按量付费折扣（相对官方挂牌价）
//
// 越界档位回落 1.0（原价）：倍率直接乘在钱上，取不到值时既不多收也不少收。
func PaygTierDiscount(tier int) float64 {
	if tier < 0 || tier > len(paygTierDiscounts)-1 {
		return 1
	}
	paygTierMu.RLock()
	v, ok := paygTierOverride[tier]
	paygTierMu.RUnlock()
	if ok && v > 0 && v <= 1 {
		return v
	}
	return paygTierDiscounts[tier]
}

// SetPaygTierDiscount 覆盖某档位折扣（后台改价用，v<=0 或 >1 视为重置为出厂值）
func SetPaygTierDiscount(tier int, v float64) {
	if tier < 0 || tier > len(paygTierDiscounts)-1 {
		return
	}
	paygTierMu.Lock()
	defer paygTierMu.Unlock()
	if v <= 0 || v > 1 {
		delete(paygTierOverride, tier)
		return
	}
	paygTierOverride[tier] = v
}

// paygTierFactorFor 本次调用的档位折扣系数（从实际使用的源推导）
//
// 与跨档加价取同一个来源（实际源而不是请求模型名）：同一模型名可能挂在
// 多个档位的源上，只有实际源才代表这次真正用了哪一档的资源。
// 取不到源时返回 1.0（原价），不凭空打折也不凭空加价。
func (a *App) paygTierFactorFor(sourceID int) float64 {
	if a == nil || sourceID <= 0 {
		return 1
	}
	src := a.SourceByID(sourceID)
	if src == nil {
		return 1
	}
	// 后台配置的档位百分比（相对官方挂牌价）优先；取不到回落出厂值
	tier := intOf(src, "tier")
	if a != nil && tier >= 0 && tier <= 3 {
		if v := a.PaygTierPct(tier); v > 0 && v <= 1 {
			return v
		}
	}
	// 挂牌价已改为官方原价，折扣直接就是「相对官方价」的目标值
	return PaygTierDiscount(tier) / priceRuleOfficialRatio
}

// PaygTierDiscountsMap 四档当前折扣的只读快照（供后台页面展示）
func PaygTierDiscountsMap() map[int]float64 {
	out := make(map[int]float64, len(paygTierDiscounts))
	for i := range paygTierDiscounts {
		out[i] = PaygTierDiscount(i)
	}
	return out
}
