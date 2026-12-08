// pay_orders 的「余额支付」两列（2026-12-08）。
//
// ## 为什么需要 pay_method
//
// 在此之前所有订单都经过支付平台，所以「支付方式」这一列根本不存在。
// 现在多了一条不经平台的路径（余额直接扣），运营对账时必须能一眼分开：
//
//	pay_method = ''        在线支付（走平台，平台单号是退款依据）
//	pay_method = 'balance' 充值余额支付（没有平台单号，退款只能退回余额）
//
// 空串而不是 'online'：存量订单该列取默认值 ”，写 'online' 会让同一件事
// 出现两种值，筛选时必然漏掉一半。
//
// ## 为什么需要 balance_idem
//
// 在线支付天然幂等（平台回调带 out_trade_no，唯一键挡住重复入账）。
// 余额支付没有回调——用户点一次扣一次，双击 / 网络重试 / 浏览器重发
// 都会各扣一笔钱，且**不可撤销**。所以必须有客户端生成的幂等键，
// 由唯一索引 (user_id, balance_idem) 裁决重复提交。
//
// 唯一索引而不是普通索引：普通索引只能加速查询，「两个人同时提交」时
// 两边都查不到、都扣款成功，钱就扣了两次。唯一索引让第二条 INSERT
// 直接失败 → 整个事务回滚 → 扣款撤销。
package app

// schemaMigrationsBalancePay pay_orders 的余额支付两列
var schemaMigrationsBalancePay = []schemaColumn{
	{
		Table: "pay_orders", Column: "pay_method",
		DDL: "varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' " +
			"COMMENT '支付方式：空=在线支付(走平台) balance=充值余额直接支付'",
		Why: "余额支付没有平台单号，运营对账与退款判定必须能按支付方式区分，否则只能靠猜",
	},
	{
		Table: "pay_orders", Column: "balance_idem",
		DDL: "varchar(64) COLLATE utf8mb4_unicode_ci DEFAULT NULL " +
			"COMMENT '余额支付幂等键(客户端生成)；NULL=在线支付或历史单'",
		Why: "余额支付当场扣钱且不可逆，没有幂等键时双击一次就多扣一笔，只能靠人工退款",
	},
}

// schemaIndexesBalancePay 幂等键的唯一索引
//
// (user_id, balance_idem) 而不是只 balance_idem：幂等键由客户端生成，
// 两个人各用自己的随机串互不相干；加 user_id 是为了让排查时能直接按用户定位。
//
// balance_idem 允许 NULL，而 MySQL 的唯一索引对 NULL 不去重——在线支付
// 单全是 NULL，因此不会互相冲突。这正是需要的行为。
var schemaIndexesBalancePay = []schemaIndex{
	{
		Table: "pay_orders", Name: "uk_user_balance_idem",
		SQL: "CREATE UNIQUE INDEX `uk_user_balance_idem` ON `pay_orders` (`user_id`, `balance_idem`)",
		Why: "重复提交的裁决必须由数据库做：应用层先查再写，并发下两边都会查不到并各扣一次钱",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsBalancePay...)
	schemaMigrationIndexes = append(schemaMigrationIndexes, schemaIndexesBalancePay...)
}
