// 支付订单的「发货快照」与「人工复核」列（2026-12-06）。
//
// ## 为什么必须把商品配置快照进订单
//
// 改造前 pay_orders 只存 product_id，发货时（productdeliver.go 的
// orderProduct）再按 id 回查 products 表。于是出现一条真实的错发链路：
//
//	用户下单（当时 token_limit=1000、tier_mask=8、price=30 元）
//	→ 管理员改商品（token_limit=100、tier_mask=1）
//	→ 用户付款 → 发货按**改后**的配置发，用户拿到的货与付的钱对不上
//
// 更糟的是价格也来自同一行：用户看到并支付的是 30 元，发出去的却可能是
// 一份只值 10 元的包，事后没有任何数据能证明「他当时买的是什么」。
//
// 因此下单那一刻就把**决定发货内容**的字段抄进订单行。发货优先读快照，
// 只有历史订单（快照列为空）才回退到回查商品——这样改造前的存量单
// 行为完全不变。
//
// ## 为什么还要 review_state
//
// 平台报 PAID 但本地已 CLOSED/FAILED 时（关单与到账竞态），旧实现只打
// 一行日志（paystate.go 的 payDecisionManual），既没有库内锚点也没有
// 管理端入口——钱收了、货没发，且第二天就没人知道有这回事。review_state
// 把这件事变成可查询、可筛选的状态。
package app

// schemaMigrationsOrderSnapshot 发货快照列
//
// 全部允许 NULL：NULL = 历史订单（未快照），发货侧回退到回查 products。
// 不能给 NOT NULL DEFAULT 0——那会让「额度包 token_limit 就是 0（不限）」
// 与「没有快照」变成同一个值，回退逻辑失效。
var schemaMigrationsOrderSnapshot = []schemaColumn{
	{
		Table: "pay_orders", Column: "product_kind",
		DDL: "varchar(16) COLLATE utf8mb4_unicode_ci DEFAULT NULL " +
			"COMMENT '下单时的商品类型快照(tier/quota/topup)；NULL=历史单，按 product_id 回查'",
		Why: "商品类型决定发什么货；付款前被改类型会让用户拿到与付款时不同的东西",
	},
	{
		Table: "pay_orders", Column: "snap_tier_mask",
		DDL: "int(11) DEFAULT NULL COMMENT '下单时的档位掩码快照；NULL=历史单'",
		Why: "档位包发的是「下单时承诺的档位」，不能按付款时的商品配置发",
	},
	{
		Table: "pay_orders", Column: "snap_token_limit",
		DDL: "bigint(20) DEFAULT NULL COMMENT '下单时的额度上限快照；NULL=历史单'",
		Why: "额度包发的是「下单时承诺的 token 量」，改价改量后不得追溯影响已下单用户",
	},
	{
		Table: "pay_orders", Column: "snap_expire_days",
		DDL: "int(11) DEFAULT NULL COMMENT '下单时的有效期天数快照；NULL=历史单'",
		Why: "有效期同样属于成交条件，必须与下单时一致",
	},
	// —— 分项额度快照（2026-12-06）——
	//
	// 与上面三列同一理由，但漏了它的后果更隐蔽：商品从「分项包」改成
	// 「历史包」（管理员清空三项额度）后，快照里只有 token_limit，
	// 发货就会发成历史包——用户付的是分项包的钱，拿到的却按旧口径扣，
	// 额度掉得快数倍，而订单与商品两条数据都看不出哪里错了。
	//
	// 同样允许 NULL：NULL = 历史订单（未快照），发货侧回退到回查商品。
	{
		Table: "pay_orders", Column: "snap_tokens_hit",
		DDL: "bigint(20) DEFAULT NULL COMMENT '下单时的分项额度快照：缓存命中输入；NULL=历史单'",
		Why: "分项包必须按下单时的三项额度发货，否则付款前改商品会把分项包发成历史包",
	},
	{
		Table: "pay_orders", Column: "snap_tokens_miss",
		DDL: "bigint(20) DEFAULT NULL COMMENT '下单时的分项额度快照：缓存未命中输入；NULL=历史单'",
		Why: "同上：未命中输入是最容易与命中混淆的一项，漏快照会让发货口径整体错位",
	},
	{
		Table: "pay_orders", Column: "snap_tokens_out",
		DDL: "bigint(20) DEFAULT NULL COMMENT '下单时的分项额度快照：输出；NULL=历史单'",
		Why: "输出是最贵的分项，按下单时的值发货才对得上用户付的价",
	},
	{
		Table: "pay_orders", Column: "snap_version",
		DDL: "varchar(8) COLLATE utf8mb4_unicode_ci DEFAULT NULL " +
			"COMMENT '下单时的额度包版本快照(0=谷价版/50=均衡版/100或空=全峰版)；NULL=历史单或非额度包'",
		Why: "发货重建的商品没有备注，而批次备注里的版本标记（峰时约束判据）由版本推导；" +
			"不快照版本，谷价版/均衡版订单发货后峰时约束失效",
	},
	{
		Table: "pay_orders", Column: "stock_state",
		DDL: "varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' " +
			"COMMENT '库存占用状态：RESERVED=已占一份 RELEASED=已归还 空=历史单或未挂商品'",
		Why: "建单失败与超时关单都会归还库存，两条路径并发时会把一份货还成两份（库存虚增→超卖）",
	},
	{
		Table: "pay_orders", Column: "review_state",
		DDL: "varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' " +
			"COMMENT '人工复核标记：空=无需复核 PAID_LOCAL_CLOSED=平台已付但本地已关单/失败'",
		Why: "关单与到账竞态下钱已收、货未发，必须留下可查询的锚点而不是只打日志",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsOrderSnapshot...)
}
