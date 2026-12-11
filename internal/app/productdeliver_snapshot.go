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
//
// ## 版本从哪里来（2026-12-11）
//
// 快照重建的 Product 没有库存表里的 Remark；而批次备注里的版本标记
// （谷价版/峰谷各半版，峰时约束的判据）由版本推导。下单时把版本快照进
// 订单（snap_version），发货时回填成 remark 标记——这样谷价版/均衡版
// 订单发货后，批次备注里才有版本标记，峰时约束才生效。
func (a *App) effectiveOrderProduct(order *PayOrder) (product *Product, missing bool) {
	if order == nil {
		return nil, false
	}
	// 只判快照，不判 product_id（2026-12-08 改）
	//
	// 自定义额度包**没有商品行**（用户自己填金额，商品表里没有这一条），
	// 它的货全部靠快照描述。旧判据要求 product_id 非空，自定义单会被
	// 判成「没挂商品 = 充值」→ 用户付了额度包的钱，到账变成余额。
	//
	// 去掉这个条件不会误伤充值单：充值单根本不写快照（product_kind 为
	// NULL，HasSnapshot 为 false），两者由同一个字段区分，不靠 product_id。
	if order.HasSnapshot {
		// 快照里的名称取订单标题：它在下单时由商品名生成，
		// 是同一时刻的真相，且不会因为商品改名而对不上账单。
		// 分项三列一并取快照值（2026-12-06）：下单时是分项包，就必须发
		// 分项包。回查商品会把「付款前被管理员清空三项额度」后的配置
		// 发出去——用户按分项价付钱却拿到历史包，额度掉速数倍，
		// 而订单与商品两条数据都看不出哪里错了。
		//
		// 三项全 0 且快照存在 = 下单时商品本来就是历史商品（正常路径），
		// 不是「没有快照」——后者由 HasSnapshot 判定，与这里无关。
		// 版本标记回填成 remark（见文件头注释）：全峰版（空）不回填，
		// 与「备注里没有版本标记 = 全峰版」的既有判据一致。
		return &Product{
			ID:         atoiSafe(order.ProductID),
			Name:       order.Subject,
			Kind:       order.ProductKind,
			TierMask:   order.SnapTierMask,
			TokenLimit: order.SnapTokenLimit,
			TokensHit:  order.SnapTokensHit,
			TokensMiss: order.SnapTokensMiss,
			TokensOut:  order.SnapTokensOut,
			ExpireDays: order.SnapExpireDays,
			Enabled:    1,
			Remark:     PlanVersionMarkOf(order.SnapVersion),
		}, false
	}
	return a.orderProduct(order)
}
