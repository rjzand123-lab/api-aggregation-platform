// 支付发货的崩溃恢复（2026-12-06）：订单级租约 + 唯一发货记录。
//
// ## 为什么需要
//
// settlePaidOrder 先用 status='CREATED' 条件 UPDATE 把订单改成 PAID，
// 之后才调 deliverPaidOrder 发货。两条语句之间没有原子性：进程在这中间
// 退出（重启 / 被 kill / OOM），订单就永久停在「PAID + deliver_state 空」。
// 重复回调又因为「订单已 PAID」被 paySettleDecision 判成 skip，
// 于是钱收了、货永远发不出去，且没有任何自动路径会再碰它。
//
// ## 为什么不能「扫所有 PAID 且 deliver_state 空」
//
// 那个条件会把两类正常订单也扫进来：
//
//	① 自定义金额充值（product_id 空）：本来就没有货可发，deliver_state
//	   永远是空 —— 每轮都被扫到，日志被刷爆；
//	② 刚入账、正在发货中的订单：与仍在运行的执行者并发发货 = 重复加钱。
//
// 所以扫描条件收紧成「PAID + 商品存在 + deliver_state 空 + 超过宽限期
// + 租约可用 + 记录未开始发货」，且发货前还要过一道唯一记录闸
// （见 paydeliver_record.go）。
//
// ## 为什么租约与记录两样都要
//
// 租约回答「现在谁来发」（并发恢复者只能有一个拿到），记录回答
// 「副作用开始过没有」（崩溃后能判断要不要续做）。只有租约时，
// 「发货途中崩溃」会被整单重跑一遍 → 重复加余额 / 发包 / 月卡；
// 只有记录时，两个恢复者会互相覆盖记录状态。
//
// 版本号与 migrate.go 的 currentSchemaVersion 同源维护（本文件不 bump）。
package app

import "strings"

// schemaMigrationsDeliverRecover 发货恢复所需的两个列（pay_orders）
//
// 刻意不新建「发货任务表」来存租约：租约是订单的一个瞬时属性，
// 存回订单行才能用**同一条 UPDATE** 把「状态仍是 PAID + 发货未开始」
// 与「租约可用」写进同一个 WHERE —— 分成两张表就必然出现
// 「读到可以发、写时订单已变」的窗口。
var schemaMigrationsDeliverRecover = []schemaColumn{
	{
		Table: "pay_orders", Column: "deliver_lease_until",
		DDL: "datetime DEFAULT NULL COMMENT '发货认领租约到期时刻(NULL=无租约)；崩溃恢复靠它保证同一订单只有一个执行者'",
		Why: "没有租约时，两个恢复者会对同一笔单同时发货 → 重复加余额/发包/月卡",
	},
	{
		Table: "pay_orders", Column: "deliver_lease_owner",
		DDL: "varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' " +
			"COMMENT '当前/最近一次发货认领者(主机名#进程#序号)，审计与排障用'",
		Why: "只记租约到期时间回答不了「谁在发这一单」，出问题只能翻日志猜",
	},
}

// schemaMigrationDeliverRecordTables 唯一发货记录表
//
// 为什么不用 pay_orders 上的一个布尔列：
//
//	布尔列只能表达「发过 / 没发过」，而崩溃恢复最需要的是第三种事实——
//	「开始发了、但不知道发完没有」。这个状态必须与副作用**写之前**落库，
//	并且带唯一键，才能让「两个执行者只有一个能开始」成为数据库保证。
var schemaMigrationDeliverRecordTables = []string{
	strings.Join([]string{
		"CREATE TABLE IF NOT EXISTS `pay_deliver_records` (",
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,",
		"  `out_trade_no` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT 'pay_orders.out_trade_no(发货幂等闸，唯一)',",
		"  `user_id` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'users.id(排查用，发货逻辑不依赖它)',",
		"  `product_id` varchar(64) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '下单时的商品 id',",
		"  `amount_fen` int(11) NOT NULL DEFAULT '0' COMMENT '订单金额(分)',",
		"  `state` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'PREPARED' COMMENT 'PREPARED=已登记未开始 APPLYING=发货已开始(副作用可能已落库) DELIVERED/FAILED/PARTIAL=与订单 deliver_state 同义 SKIPPED=无需发货 UNCERTAIN=需人工核对',",
		"  `owner` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '最近一次执行者标识',",
		"  `note` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '最近一次状态说明(人工排查入口)',",
		"  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,",
		"  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,",
		"  PRIMARY KEY (`id`),",
		"  UNIQUE KEY `uk_out_trade_no` (`out_trade_no`)",
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='支付发货唯一记录(崩溃恢复的幂等闸，永不自动清理)'",
	}, "\n"),
}

// schemaIndexesDeliverRecover 恢复扫描的索引
//
// 扫描条件 = status + deliver_state + paid_at，三者都在索引里才能把范围
// 收到「极少数卡住的单」；缺索引时每分钟全表扫 pay_orders。
var schemaIndexesDeliverRecover = []schemaIndex{
	{
		Table: "pay_orders", Name: "idx_deliver_recover",
		SQL: "CREATE INDEX `idx_deliver_recover` ON `pay_orders` (`status`, `deliver_state`, `paid_at`)",
		Why: "崩溃恢复每分钟按 status+deliver_state+paid_at 扫一次，缺索引会全表扫订单表",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsDeliverRecover...)
	schemaMigrationIndexes = append(schemaMigrationIndexes, schemaIndexesDeliverRecover...)
	// 建表项挂到支付表清单（migrate_orders.go）末尾：RunMigrations 已经在
	// 遍历 schemaMigrationPayTables，追加到这里不需要改 migrate_part3.go，
	// 也不会漏进 migrationMark 的指纹（它按表名计算，追加即自动纳入）。
	schemaMigrationPayTables = append(schemaMigrationPayTables, schemaMigrationDeliverRecordTables...)
}
