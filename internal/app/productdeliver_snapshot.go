// 发货时取「用户付款所对应的那份商品条件」（2026-12-06）。
//
// 从 productdeliver.go 拆出的理由：那边讲「发什么货、失败怎么标记」，
// 本文件只回答一个问题——**按哪份配置发**。这是两个不同的判断，
// 混在一起时最容易把「快照优先、历史单回退」这段写漏。
package app

// effectiveOrderProduct 解析订单应当发货的商品条件
//
// 优先用下单时写进订单的快照（product_kind / snap_* 列）：
// 用户付款买的是下单那一刻看到的成交条件，付款前管理员改商品
// （改额度量、改档位、改有效期、甚至改类型）都不该追溯影响这笔单。
//
// 快照列为 NULL 的历史订单回退到按 product_id 回查 products，
// 与改造前行为完全一致——存量单不会因为这次改动而发不出货。
//
// missing 的含义与改造前相同：挂了商品但查不到（商品已被删）。
// 快照路径下商品被删也能发货，因此不会走「按充值兜底」。
func (a *App) effectiveOrderProduct(order *PayOrder) (product *Product, missing bool) {
	if order == nil {
		return nil, false
	}
	if order.HasSnapshot && order.ProductID != "" {
		// 快照里的名称取订单标题：它在下单时由商品名生成，
		// 是同一时刻的真相，且不会因为商品改名而对不上账单。
		return &Product{
			ID:         atoiSafe(order.ProductID),
			Name:       order.Subject,
			Kind:       order.ProductKind,
			TierMask:   order.SnapTierMask,
			TokenLimit: order.SnapTokenLimit,
			ExpireDays: order.SnapExpireDays,
			Enabled:    1,
		}, false
	}
	return a.orderProduct(order)
}
