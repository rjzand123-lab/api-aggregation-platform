// 阶段 6 账本域建表迁移：money_accounts / ledger_entries / holds。
// 挂载：init() 把表清单追加进 schemaMigrationTables（不改 migrate.go）；RunMigrations 逐个 CREATE TABLE IF NOT EXISTS，幂等、无数据破坏。
// 表结构依据 p6 §3.2：money_accounts（owner_type/owner_id 唯一，available_u + frozen_u 为 µ 元，version 乐观并发）；
// ledger_entries（只增不改不删，冲正写反向分录，idempotency_key 唯一，索引 (account_id, created_at)/(request_id)/(entry_type, created_at)）；
// holds（request_id 唯一，status active/settled/released/reversed/expired，expires_at/lease_until 供恢复扫描）。金额列一律 bigint 存 µ 元。
package app

// 账本域三张表（幂等 DDL；反引号逐列转义，与 migrate.go 里的写法一致）
var schemaBillingV2LedgerTables = []string{
	"CREATE TABLE IF NOT EXISTS `money_accounts` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `owner_type` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '归属类型 user/pool/platform'," +
		"  `owner_id` bigint(20) NOT NULL DEFAULT '0' COMMENT '归属对象 id（users.id 等，按 owner_type 解释）'," +
		"  `available_u` bigint(20) NOT NULL DEFAULT '0' COMMENT '可用余额（µ 元，1 元=1_000_000）'," +
		"  `frozen_u` bigint(20) NOT NULL DEFAULT '0' COMMENT '冻结余额（µ 元，预扣未结算）'," +
		"  `version` bigint(20) NOT NULL DEFAULT '0' COMMENT '乐观并发版本号（每次变动 +1）'," +
		"  `updated_at` datetime NOT NULL," +
		"  PRIMARY KEY (`id`)," +
		"  UNIQUE KEY `uniq_owner` (`owner_type`,`owner_id`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='资金账户（账本域，余额由 ledger_entries 派生）'",

	"CREATE TABLE IF NOT EXISTS `ledger_entries` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `account_id` bigint(20) unsigned NOT NULL COMMENT 'money_accounts.id'," +
		"  `entry_type` varchar(24) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT 'recharge/grant/hold/hold_release/settle/refund/adjust/reversal/plan_purchase/plan_consume/plan_expire/plan_refund'," +
		"  `amount_u` bigint(20) NOT NULL DEFAULT '0' COMMENT '带符号金额（µ 元），= 可用余额变动'," +
		"  `balance_after_u` bigint(20) NOT NULL DEFAULT '0' COMMENT '分录后可用余额（µ 元）'," +
		"  `frozen_delta_u` bigint(20) NOT NULL DEFAULT '0' COMMENT '冻结余额变动（µ 元，带符号）'," +
		"  `request_id` varchar(64) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '关联请求号'," +
		"  `request_log_id` bigint(20) unsigned DEFAULT NULL COMMENT 'request_logs.id'," +
		"  `idempotency_key` varchar(128) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '幂等键（唯一，防重扣核心）'," +
		"  `ref_entry_id` bigint(20) unsigned DEFAULT NULL COMMENT '冲正时指向被冲正分录 id'," +
		"  `meta_json` text COLLATE utf8mb4_unicode_ci COMMENT '附加信息 JSON（原因/明细）'," +
		"  `operator` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '操作人（管理员调整/冲正）'," +
		"  `created_at` datetime NOT NULL," +
		"  PRIMARY KEY (`id`)," +
		"  UNIQUE KEY `uniq_idempotency_key` (`idempotency_key`)," +
		"  KEY `idx_account_created` (`account_id`,`created_at`)," +
		"  KEY `idx_request_id` (`request_id`)," +
		"  KEY `idx_type_created` (`entry_type`,`created_at`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='不可变账本（只增不改不删，冲正写反向分录；不参与 15 天清理）'",

	"CREATE TABLE IF NOT EXISTS `holds` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `request_id` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '请求号（唯一，一笔请求一个预扣单）'," +
		"  `account_id` bigint(20) unsigned NOT NULL COMMENT 'money_accounts.id'," +
		"  `amount_u` bigint(20) NOT NULL DEFAULT '0' COMMENT '预扣（冻结）金额（µ 元）'," +
		"  `estimated_u` bigint(20) NOT NULL DEFAULT '0' COMMENT '预估费用（µ 元，与 amount_u 可能不同）'," +
		"  `actual_u` bigint(20) DEFAULT NULL COMMENT '实际结算金额（µ 元，NULL=未结算）'," +
		"  `has_actual` tinyint(4) NOT NULL DEFAULT '0' COMMENT '1=已写入实际金额（含 0 元的免费模型）'," +
		"  `status` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'active' COMMENT 'active/settled/released/reversed/expired'," +
		"  `reason` varchar(128) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '释放/冲正原因'," +
		"  `created_at` datetime NOT NULL," +
		"  `updated_at` datetime NOT NULL," +
		"  `expires_at` datetime NOT NULL COMMENT '预扣过期时间（崩溃恢复 Worker 扫描）'," +
		"  `lease_owner` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '恢复 Worker 租约持有者'," +
		"  `lease_until` datetime DEFAULT NULL COMMENT '租约截止时间（NULL=无租约）'," +
		"  `settle_entry_id` bigint(20) unsigned NOT NULL DEFAULT '0' COMMENT '结算分录 id（ledger_entries.id）'," +
		"  PRIMARY KEY (`id`)," +
		"  UNIQUE KEY `uniq_request_id` (`request_id`)," +
		"  KEY `idx_status_expires` (`status`,`expires_at`)," +
		"  KEY `idx_account_created` (`account_id`,`created_at`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='预扣/冻结单（holds）'",
}

func init() {
	// 与仓库其他 migrate_*.go 同一范式：表清单登记到全局迁移列表，
	// migrate.go 的 RunMigrations 会逐个 CREATE TABLE IF NOT EXISTS。
	schemaMigrationTables = append(schemaMigrationTables, schemaBillingV2LedgerTables...)
}
