// 阶段 6 对账域建表迁移：reconciliation_runs / finance_anomalies（任务 6.9）。
// 范式同 migrate_billingv2_ledger.go：DDL 放进包级切片，init() 追加到 schemaMigrationTables，RunMigrations 逐条 IF NOT EXISTS。
// reconciliation_runs 一次对账：kind(daily|manual)、status(ok|failed)、起止时间、summary_json、anomaly_count；
// finance_anomalies 每条差异：kind、severity、account_id、user_id、request_id、detail_json、status(open|resolved|ignored)、resolution/resolved_by/resolved_at。
// 详见 ADR 0006 §7、§12。
package app

// schemaBillingV2ReconcileTables 对账域两张表（幂等 DDL）
var schemaBillingV2ReconcileTables = []string{
	"CREATE TABLE IF NOT EXISTS `reconciliation_runs` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `kind` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'daily' COMMENT 'daily|manual'," +
		"  `status` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'ok' COMMENT 'ok|failed'," +
		"  `started_at` bigint(20) NOT NULL DEFAULT '0' COMMENT '开始时刻（unix 秒）'," +
		"  `finished_at` bigint(20) NOT NULL DEFAULT '0' COMMENT '结束时刻（unix 秒）'," +
		"  `summary_json` text COLLATE utf8mb4_unicode_ci COMMENT '对账汇总（各表检查数、按 kind 计数）'," +
		"  `anomaly_count` bigint(20) NOT NULL DEFAULT '0' COMMENT '本次检出异常数'," +
		"  PRIMARY KEY (`id`)," +
		"  KEY `idx_started_at` (`started_at`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='对账执行记录（每日/手动）'",

	"CREATE TABLE IF NOT EXISTS `finance_anomalies` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `run_id` bigint(20) unsigned NOT NULL DEFAULT '0' COMMENT 'reconciliation_runs.id'," +
		"  `kind` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT 'balance_mismatch|orphan_hold|missing_settle|settle_no_request|negative_balance|plan_overdraw|snapshot_missing'," +
		"  `severity` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'warning' COMMENT 'info|warning|critical'," +
		"  `account_id` bigint(20) unsigned NOT NULL DEFAULT '0' COMMENT 'money_accounts.id（0=无）'," +
		"  `user_id` bigint(20) unsigned NOT NULL DEFAULT '0' COMMENT 'users.id（0=无）'," +
		"  `request_id` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '关联请求号（或 plan:<purchase_id>）'," +
		"  `detail_json` text COLLATE utf8mb4_unicode_ci COMMENT '差异明细 JSON'," +
		"  `status` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'open' COMMENT 'open|resolved|ignored'," +
		"  `resolution` varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '处理说明'," +
		"  `resolved_by` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '处理人'," +
		"  `resolved_at` bigint(20) NOT NULL DEFAULT '0' COMMENT '处理时刻（unix 秒）'," +
		"  `created_at` bigint(20) NOT NULL DEFAULT '0' COMMENT '检出时刻（unix 秒）'," +
		"  PRIMARY KEY (`id`)," +
		"  KEY `idx_run` (`run_id`)," +
		"  KEY `idx_status_kind` (`status`,`kind`)," +
		"  KEY `idx_account` (`account_id`)," +
		"  KEY `idx_created` (`created_at`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='财务异常（对账差异，修复只走调整/冲正分录）'",
}

func init() {
	schemaMigrationTables = append(schemaMigrationTables, schemaBillingV2ReconcileTables...)
}
