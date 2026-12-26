// 阶段 6 长期账本流水表 balance_logs_v2（p6 §3.2）：µ 元 bigint 列、不参与 15 天清理。
// 写入见 billingv2_adapter.go 的 insertBalanceLogs；init 追加到 schemaMigrationTables。
package app

// schemaBillingV2BalanceLogsTables 阶段 6 长期流水表（1 张）
var schemaBillingV2BalanceLogsTables = []string{
	"CREATE TABLE IF NOT EXISTS `balance_logs_v2` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `user_id` int(10) unsigned NOT NULL COMMENT '所属用户ID'," +
		"  `client_key_id` int(10) unsigned DEFAULT NULL COMMENT '触发消费的密钥ID'," +
		"  `type` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT 'recharge/grant/consume/adjust 等'," +
		"  `amount_u` bigint(20) NOT NULL DEFAULT '0' COMMENT '变动金额（µ 元），入账为正、扣减为负'," +
		"  `balance_after_u` bigint(20) NOT NULL DEFAULT '0' COMMENT '变动后可用余额（µ 元）'," +
		"  `frozen_delta_u` bigint(20) NOT NULL DEFAULT '0' COMMENT '冻结变动（µ 元，带符号）'," +
		"  `grant_part` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '本次礼品/赠送部分（元）'," +
		"  `model` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `source_id` int(10) unsigned DEFAULT NULL," +
		"  `prompt_tokens` int(11) NOT NULL DEFAULT '0'," +
		"  `completion_tokens` int(11) NOT NULL DEFAULT '0'," +
		"  `cached_tokens` int(11) NOT NULL DEFAULT '0'," +
		"  `request_log_id` bigint(20) unsigned DEFAULT NULL COMMENT '关联 request_logs.id'," +
		"  `remark` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `operator` varchar(50) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `idempotency_key` varchar(128) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '幂等键（双写落库标识）'," +
		"  `ledger_entry_id` bigint(20) unsigned DEFAULT NULL COMMENT 'ledger_entries.id（关联账本分录）'," +
		"  `request_id` varchar(64) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '关联请求号'," +
		"  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"  PRIMARY KEY (`id`)," +
		"  KEY `idx_user_created` (`user_id`,`created_at`)," +
		"  KEY `idx_type_created` (`type`,`created_at`)," +
		"  KEY `idx_request_id` (`request_id`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='长期余额流水 v2（µ 元；不参与 15 天清理）'",
}

func init() {
	// 同 migrate_billingv2_ledger.go：表清单登记到全局迁移列表，
	// RunMigrations 逐个 CREATE TABLE IF NOT EXISTS（幂等）。
	schemaMigrationTables = append(schemaMigrationTables, schemaBillingV2BalanceLogsTables...)
}
