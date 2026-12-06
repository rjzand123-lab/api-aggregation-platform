// 商品定价的批量计算（2026-12-06）。
//
// ## 为什么需要这个文件
//
// 商品列表页对每个商品调一次 ProductPriceFor，而它内部每次都调
// userTierLevel —— 那是 3 次数据库查询（client_keys + UserExtraTierMask
// + TierPlanMask）。实测 24 个商品 = 24 次完全相同的用户档位查询，
// 占整页耗时约 88%（列表本身仅 664µs，定价 4986µs）。
//
// 用户在**一次请求内**的档位绝不会变，重复查 24 次纯属浪费。
// 本文件把「档位」提到循环外只算一次，再批量套价。
//
// ## 为什么不做缓存
//
// 这是「同一次请求内的重复查询」，不是「跨请求的重复查询」。
// 缓存会引入失效一致性问题（用户买了月卡、档位变了怎么办），
// 而这里只要在调用处算一次就彻底没有该问题——不缓存就没有失效。
package app

// ProductPriceContext 一次请求内复用的定价上下文
//
// 由 NewProductPriceContext 算一次用户档位，之后对任意商品套价，
// 不再产生任何数据库查询。
type ProductPriceContext struct {
	userTier int
}

// NewProductPriceContext 计算用户档位（**每请求调用一次**）
func (a *App) NewProductPriceContext(userID int) *ProductPriceContext {
	return &ProductPriceContext{userTier: a.userTierLevel(userID)}
}

// Price 用已算好的档位给单个商品定价
//
// 与 ProductPriceFor 的口径**必须完全一致**（含向下取整与
// crossTierFactors 的边界处理）。两者不一致会让「列表价」与
// 「下单价」出现差异——那是误导性定价，比慢更严重。
func (c *ProductPriceContext) Price(p *Product) int {
	if p == nil {
		return 0
	}
	if p.Kind == ProductKindTopup || p.TierMask == 0 {
		return p.PriceFen
	}
	productTier := SingleTierOf(p.TierMask)
	span := productTier - c.userTier
	if span <= 0 {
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
