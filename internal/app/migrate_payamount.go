// 支付订单「实付金额」列（pay_amount，2026-12-03）。
//
// 从 migrate.go 拆出的独立迁移文件（范式同 migrate_deliver.go /
// migrate_grantkind.go）：migrate.go 已 240 行，再塞一条就撞死线。
//
// ## 为什么订单金额之外还要一列实付金额
//
// 平台文档七写明：**实付金额 = 商品金额 + 附加费**，下单响应里的 amount
// 是实付。附加费由平台按通道配置（不同上游商户号、不同费率），我们既算不出
// 也不该收进余额。
//
// 只有一列 amount 时，「平台开了附加费」这件事无处可存，只能：
//   - 拿订单金额去比实付 → 必然不等 → 全部下单失败（改造前就是这样）
//   - 或干脆不校验 → 用户付 6.3 元、我们记 6 元，账对不上且无痕迹
//
// 两列各有各的用途，不能合并：
//
//	amount      我方订单金额 = **入账金额**（余额只加这个数）
//	pay_amount  平台回报实付 = **比对金额**（回调/查单都拿它比）
//
// 默认 0 表示「平台没回报或旧数据」，读取侧由 expectedPayFen 退回订单金额，
// 因此存量订单行为与改造前完全一致。
package app

// schemaMigrationsPayAmount 实付金额列
//
// 由 init 追加到 schemaMigrationsCore 末尾，由 migrate_part3.go 的
// RunMigrations 统一执行，幂等（先查 information_schema）。
var schemaMigrationsPayAmount = []schemaColumn{
	{
		Table: "pay_orders", Column: "pay_amount",
		DDL: "int(11) NOT NULL DEFAULT '0' " +
			"COMMENT '平台回报的实付金额(分)=订单金额+附加费；0=未回报，按 amount 处理'",
		Why: "平台实付含附加费，与订单金额不同。没有这一列就只能拿订单金额去比，" +
			"平台一开附加费所有下单都失败；或者不校验，实付与入账金额对不上且无痕迹",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsPayAmount...)
}
