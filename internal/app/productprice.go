// 商品的「按等级定价」：同一个额度包，不同档位的用户买它价格不同。
//
// ## 需求（2026-12-05 需求方原话）
//
// 「初级密钥的用户调用最高，需要付费 1.6 倍还是 2 倍来着。然后按照 90%
// 缓存命中率/元的价格去制作额度包。但是，每个等级的额度包价格又不一样。」
//
// 所以价格不是商品表里的一个固定值，而是：
//
//	实付价 = 商品基准价 × 该用户买这个包要跨几档的倍率
//
// ## 为什么用「跨档倍率」而不是另造一套折扣表
//
// 因为用户心里已经在算这笔账了：他不买包，按量付费调最高档就要付 ×2.0。
// 若买包用另一套折扣，他会发现「买包的价格和我自己算的对不上」，
// 而算不清的东西不会买。用同一个倍率表（crossTierFactors），
// 用户能自己验证：买包 = 一次性把跨档加价付掉。
//
// ## 基准档位怎么取
//
// 用密钥生效档位（ClientTierLevel），与计费口径完全一致。
// 不能用 users.level——它只有 0/1，初级和中级用户会是同一个价，
// 而他们实际面临的跨档加价根本不同。
package app

// ProductPriceFor 某用户买某商品的实际应付金额（分）
//
// 只对**带档位的商品**（tier / quota 且有 tier_mask）按等级调价：
//
//	topup        充值，没有档位概念，永远原价
//	tier_mask=0  只加量不解锁档位，永远原价
//
// 其余情况按「用户当前档位 → 商品档位」跨几档加价。
//
// ## 为什么要对 quota（额度包）也调价
//
// 额度包的 tier_mask 决定「这个包能调哪些档位的源」。初级用户买
// 「最高档额度包」，等于一次性拿到最高档的调用权——这与他按量付费
// 调最高档要多付 ×2.0 是同一件事，价格理应一致。
//
// ## 向下取整而不是四舍五入
//
// 金额取整到分。用向上取整会让每个包多收 1 分，用户对账时看到
// 「标价 9.9 实付 9.91」会认为系统在乱收费；向下取整最多少收 1 分，
// 方向安全（宁可少收）。
func (a *App) ProductPriceFor(userID int, p *Product) int {
	if p == nil {
		return 0
	}
	if p.Kind == ProductKindTopup || p.TierMask == 0 {
		return p.PriceFen
	}
	// 商品开放的档位 → 该用户要跨几档
	productTier := SingleTierOf(p.TierMask)
	userTier := a.userTierLevel(userID)
	span := productTier - userTier
	if span <= 0 {
		// 用户档位已不低于商品档位：原价（不减免，同 CrossTierFactor 口径）
		return p.PriceFen
	}
	if span >= len(crossTierFactors) {
		span = len(crossTierFactors) - 1
	}
	factor := crossTierFactors[span]
	if factor <= 1.0 {
		return p.PriceFen
	}
	return int(float64(p.PriceFen) * factor)
}

// ProductPriceFactorFor 该用户买该商品的加价倍率（1.0 = 原价）
//
// 单独暴露给展示层：用户端要能解释「为什么我看到的是这个价」，
// 只给最终金额而不给倍率，用户会以为商品涨价了。
func (a *App) ProductPriceFactorFor(userID int, p *Product) float64 {
	if p == nil || p.Kind == ProductKindTopup || p.TierMask == 0 {
		return 1.0
	}
	price := a.ProductPriceFor(userID, p)
	if p.PriceFen <= 0 {
		return 1.0
	}
	// 用整数金额反算，保证「展示的倍率 × 基准价 = 实际扣款」
	return roundTo(float64(price)/float64(p.PriceFen), 4)
}

// userTierLevel 该用户当前的档位序号（0..3），用于商品定价
//
// 取「该用户所有密钥里最高的生效档位」，与钱包页展示（walletUserLevel）
// 同口径。为什么取最高：同一用户可能有多把不同档位的密钥，买包时
// 按他最有利的那把算——按低档那把定价等于对同一个用户收两次跨档费。
//
// 读不到密钥（新注册用户还没建密钥）时按 0（初级）处理：
// 那正是他要跨的档数最多、价格最高的情况，方向上是「先按贵算」，
// 而不是悄悄给一个用户本不该有的折扣。
// ProductUserTier 该用户当前的档位序号（0..3），供商品报价展示使用
//
// 导出给 httpsrv 用：报价页要显示「你这个档位买这个包比按量付费省多少」，
// 而那个计算必须与下单时**同一个**基准，否则页面写省 30%、下单却按原价。
func (a *App) ProductUserTier(userID int) int { return a.userTierLevel(userID) }

func (a *App) userTierLevel(userID int) int {
	if a == nil || a.DB == nil || userID <= 0 {
		return 0
	}
	rows, err := a.DB.Query("SELECT key_tiers, key_type FROM client_keys WHERE user_id = ?", userID)
	if err != nil {
		return 0
	}
	extra := a.UserExtraTierMask(userID) | a.TierPlanMask(userID)
	best := 0
	for _, row := range rows {
		mask := KeyTierMask(row) | extra
		if lv := SingleTierOf(mask); lv > best {
			best = lv
		}
	}
	return best
}
