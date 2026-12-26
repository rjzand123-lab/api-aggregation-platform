// 阶段 7 T7.11/T7.12：风险事件与管理操作审计表（2 张）。
//
// 由 init 追加到 schemaMigrationTables（与 migrate_p4_tables.go 同一范式），
// IF NOT EXISTS 幂等，不新建迁移框架。DDL 依据
// docs/plan/phases/p7-security.md §3.3。注意：同节的 used_nonces 表不在本

// 文件——由 nonce 任务负责（避免同表两份 DDL 漂移；谁负责谁建）。

package app

// schemaMigrationRiskTables 阶段 7 新增的 2 张表：风险事件、管理操作审计
var schemaMigrationRiskTables = []string{
	`CREATE TABLE IF NOT EXISTS ` + "`risk_events`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`event_type`" + ` varchar(32) NOT NULL DEFAULT '' COMMENT 'key_leak / abnormal_spend / ip_violation / replay / brute_force',
  ` + "`severity`" + ` tinyint(4) NOT NULL DEFAULT '1' COMMENT '1=info 2=warn 3=high',
  ` + "`user_id`" + ` int(10) unsigned DEFAULT NULL,
  ` + "`client_key_id`" + ` int(10) unsigned DEFAULT NULL,
  ` + "`source_id`" + ` int(10) unsigned DEFAULT NULL,
  ` + "`request_log_id`" + ` bigint(20) unsigned DEFAULT NULL,
  ` + "`client_ip`" + ` varchar(45) NOT NULL DEFAULT '',
  ` + "`detail`" + ` text COMMENT '脱敏后的上下文 JSON',
  ` + "`action_taken`" + ` varchar(32) NOT NULL DEFAULT '' COMMENT 'none / alert / disable_key / block_ip',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  KEY ` + "`idx_type_time`" + ` (` + "`event_type`" + `,` + "`created_at`" + `),
  KEY ` + "`idx_key_time`" + ` (` + "`client_key_id`" + `,` + "`created_at`" + `),
  KEY ` + "`idx_created`" + ` (` + "`created_at`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='风控风险事件'`,

	`CREATE TABLE IF NOT EXISTS ` + "`admin_audit_logs`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`admin_id`" + ` int(10) unsigned NOT NULL DEFAULT '0',
  ` + "`admin_username`" + ` varchar(50) NOT NULL DEFAULT '',
  ` + "`route`" + ` varchar(64) NOT NULL DEFAULT '',
  ` + "`method`" + ` varchar(8) NOT NULL DEFAULT '',
  ` + "`target_type`" + ` varchar(32) NOT NULL DEFAULT '',
  ` + "`target_id`" + ` varchar(64) NOT NULL DEFAULT '',
  ` + "`result`" + ` tinyint(4) NOT NULL DEFAULT '1' COMMENT '1=成功 0=失败',
  ` + "`error_message`" + ` varchar(255) NOT NULL DEFAULT '',
  ` + "`client_ip`" + ` varchar(45) NOT NULL DEFAULT '',
  ` + "`user_agent`" + ` varchar(255) NOT NULL DEFAULT '',
  ` + "`request_id`" + ` varchar(64) NOT NULL DEFAULT '',
  ` + "`detail`" + ` text COMMENT '脱敏后的变更摘要',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  KEY ` + "`idx_admin_time`" + ` (` + "`admin_id`" + `,` + "`created_at`" + `),
  KEY ` + "`idx_route_time`" + ` (` + "`route`" + `,` + "`created_at`" + `),
  KEY ` + "`idx_created`" + ` (` + "`created_at`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='管理操作审计（只增不删）'`,
}

func init() {
	schemaMigrationTables = append(schemaMigrationTables, schemaMigrationRiskTables...)
}
