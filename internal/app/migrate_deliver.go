// 支付订单的「发货状态」列（deliver_state，2026-12-03）。
//
// 从 migrate.go 拆出：migrate.go 已 230 行，再塞一条迁移项就撞 240 死线。
// 拆分依据是字段归属——这里只放 pay_orders 上「钱收了、货发没发出去」这一列。
//
// ## 为什么需要单独一列
//
// 商品订单的入账分两步：先确认钱到账（status → PAID），再按商品类型发货。
// 发货可能失败（额度包插不进去、等级更新失败），而**不能因此让入账失败**——
// 返回错误会让平台重试回调，重试又因为订单已是 PAID 被跳过，结果永远不发货。
//
// 于是失败只能留痕：日志给运维看，本列给「谁需要补发」这件事一个可查询的
// 锚点。没有它的话，运维只能按时间翻日志，一多就漏。
//
// 取值：
//
//	NULL / ''     未发货（自定义金额充值没有货可发，或迁移前的历史订单）
//	DELIVERED     已发货
//	FAILED        发货失败，钱已收、货没发，需人工补发
//
// 默认 '' 而不是 'DELIVERED'：存量订单里可能就有买了商品却没发货的
// （本列就是为补这个洞加的），默认成「已发货」等于把待补发的单藏起来。
//
// 版本号随之推进到 2026120303（见 migrate.go 的 currentSchemaVersion）。
package app

// schemaMigrationsDeliverState 订单发货状态列
//
// 由 init 追加到 schemaMigrationsCore 末尾（与 migrate_grantkind.go 同一范式），
// 由 migrate_part3.go 的 RunMigrations 统一执行，幂等（先查 information_schema）。
var schemaMigrationsDeliverState = []schemaColumn{
	{
		Table: "pay_orders", Column: "deliver_state",
		DDL: "varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' " +
			"COMMENT 'DELIVERED=已发货 FAILED=发货失败待人工补发 空=无需发货或未发货'",
		Why: "发货失败时钱已收、货没发，必须有一个可查询的锚点让人去补，" +
			"否则只能按时间翻日志，待补发的单会漏",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsDeliverState...)
}
