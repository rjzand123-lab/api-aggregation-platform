// 阶段 4 智能调度与会话管理的新表建表清单（4 张）。
//
// 由 init 追加到 schemaMigrationTables（与 migrate_p3_tables.go 同一范式），
// IF NOT EXISTS 幂等，不新建迁移框架。DDL 依据 docs/plan/phases/p4-scheduler-session.md §4.2。
// 详细决策记录已移入知识库与提交说明。
package app

// schemaMigrationP4Tables 阶段 4 新增的 4 张表：熔断状态、调度决策、会话绑定、健康检查
var schemaMigrationP4Tables = []string{
	`CREATE TABLE IF NOT EXISTS ` + "`circuit_breaker_state`" + ` (
  ` + "`id`" + ` int(10) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`scope`" + ` varchar(16) NOT NULL COMMENT 'provider|channel|account',
  ` + "`target_id`" + ` bigint(20) unsigned NOT NULL COMMENT '供应商/渠道/账号 id（scope 决定）',
  ` + "`state`" + ` varchar(16) NOT NULL DEFAULT 'closed' COMMENT 'closed|open|half_open',
  ` + "`fail_count`" + ` int(11) NOT NULL DEFAULT '0' COMMENT '窗口内失败数',
  ` + "`success_count`" + ` int(11) NOT NULL DEFAULT '0' COMMENT '窗口内成功数',
  ` + "`consecutive_fail`" + ` int(11) NOT NULL DEFAULT '0',
  ` + "`last_error_code`" + ` varchar(32) NOT NULL DEFAULT '',
  ` + "`opened_at`" + ` datetime DEFAULT NULL COMMENT '进入 open 的时间',
  ` + "`open_until`" + ` datetime DEFAULT NULL COMMENT '自动恢复时间（到点转 half_open）',
  ` + "`half_open_probes`" + ` int(11) NOT NULL DEFAULT '0' COMMENT '半开期已探测次数',
  ` + "`manual_override`" + ` tinyint(4) NOT NULL DEFAULT '0' COMMENT '0=无 1=管理员强制关闭熔断',
  ` + "`updated_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_scope_target`" + ` (` + "`scope`" + `,` + "`target_id`" + `),
  KEY ` + "`idx_state`" + ` (` + "`state`" + `,` + "`open_until`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='熔断器状态（Redis 为主，本表为可查询快照）'`,

	`CREATE TABLE IF NOT EXISTS ` + "`dispatch_decisions`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`request_id`" + ` varchar(64) NOT NULL DEFAULT '' COMMENT '阶段 1 统一 Request ID',
  ` + "`client_key_id`" + ` int(10) unsigned DEFAULT NULL,
  ` + "`public_model`" + ` varchar(191) NOT NULL DEFAULT '',
  ` + "`strategy`" + ` varchar(64) NOT NULL DEFAULT '' COMMENT '最终生效策略链（逗号分隔）',
  ` + "`candidates_json`" + ` mediumtext COMMENT '候选快照：每个候选的渠道/账号/权重/评分',
  ` + "`excluded_json`" + ` mediumtext COMMENT '排除原因列表',
  ` + "`chosen_channel_id`" + ` int(10) unsigned DEFAULT NULL,
  ` + "`chosen_account_id`" + ` int(10) unsigned DEFAULT NULL,
  ` + "`chosen_upstream_model`" + ` varchar(191) NOT NULL DEFAULT '',
  ` + "`capability_snapshot_id`" + ` int(10) unsigned DEFAULT NULL,
  ` + "`reason`" + ` varchar(255) NOT NULL DEFAULT '' COMMENT '选择依据摘要',
  ` + "`session_id`" + ` varchar(191) NOT NULL DEFAULT '',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  KEY ` + "`idx_request`" + ` (` + "`request_id`" + `),
  KEY ` + "`idx_created`" + ` (` + "`created_at`" + `),
  KEY ` + "`idx_channel`" + ` (` + "`chosen_channel_id`" + `,` + "`created_at`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='调度决策审计（按采样率写入，便于排查）'`,

	`CREATE TABLE IF NOT EXISTS ` + "`session_bindings`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`session_id`" + ` varchar(191) NOT NULL COMMENT '归一化会话 ID',
  ` + "`client_key_id`" + ` int(10) unsigned DEFAULT NULL,
  ` + "`user_id`" + ` int(10) unsigned DEFAULT NULL,
  ` + "`channel_id`" + ` int(10) unsigned DEFAULT NULL,
  ` + "`provider_id`" + ` int(10) unsigned DEFAULT NULL,
  ` + "`account_id`" + ` int(10) unsigned DEFAULT NULL COMMENT 'source_keys.id',
  ` + "`account_key`" + ` varchar(64) NOT NULL DEFAULT '' COMMENT '阶段 3 account_key',
  ` + "`upstream_model`" + ` varchar(191) NOT NULL DEFAULT '',
  ` + "`public_model`" + ` varchar(191) NOT NULL DEFAULT '',
  ` + "`capability_snapshot_id`" + ` int(10) unsigned DEFAULT NULL,
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  ` + "`last_used_at`" + ` timestamp NULL DEFAULT NULL,
  ` + "`expires_at`" + ` timestamp NULL DEFAULT NULL COMMENT '绑定过期时间',
  ` + "`bind_generation`" + ` int(11) NOT NULL DEFAULT '1',
  ` + "`invalidated_reason`" + ` varchar(64) NOT NULL DEFAULT '' COMMENT '失效/迁移原因：key_gone/source_gone/circuit_open/expired/...',
  ` + "`is_active`" + ` tinyint(4) NOT NULL DEFAULT '1',
  PRIMARY KEY (` + "`id`" + `),
  KEY ` + "`idx_session`" + ` (` + "`session_id`" + `,` + "`is_active`" + `),
  KEY ` + "`idx_key`" + ` (` + "`client_key_id`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='会话绑定审计（权威状态在 Redis）'`,

	`CREATE TABLE IF NOT EXISTS ` + "`health_checks`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`scope`" + ` varchar(16) NOT NULL COMMENT 'channel|account',
  ` + "`target_id`" + ` int(10) unsigned NOT NULL,
  ` + "`check_type`" + ` varchar(32) NOT NULL DEFAULT 'http' COMMENT 'http|credential|protocol',
  ` + "`ok`" + ` tinyint(4) NOT NULL DEFAULT '0',
  ` + "`latency_ms`" + ` int(11) NOT NULL DEFAULT '0',
  ` + "`status_code`" + ` int(11) NOT NULL DEFAULT '0',
  ` + "`error_message`" + ` varchar(255) NOT NULL DEFAULT '',
  ` + "`checked_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  KEY ` + "`idx_target`" + ` (` + "`scope`" + `,` + "`target_id`" + `,` + "`checked_at`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='主动健康检查结果（被动统计仍以 request_logs 为准）'`,
}

func init() {
	schemaMigrationTables = append(schemaMigrationTables, schemaMigrationP4Tables...)
}
