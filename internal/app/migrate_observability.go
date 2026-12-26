// 阶段 8：可观测性与监控日志迁移（request_logs 指标补列、指标表、告警表、归档索引）。
// 表进 schemaMigrationTables，列进 schemaMigrationsCore，索引进 schemaMigrationIndexes，由 init 追加。
package app

// schemaMigrationsObservabilityCols request_logs 缺失的指标/诊断补列
var schemaMigrationsObservabilityCols = []schemaColumn{
	{
		Table: "request_logs", Column: "protocol",
		DDL: "varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '客户端协议 openai/anthropic/responses'",
		Why: "按入站协议统计请求量与成功率，缺列时协议维度指标恒为空",
	},
	{
		Table: "request_logs", Column: "upstream_model",
		DDL: "varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '实际上游模型'",
		Why: "按上游真实模型排查与成本核算（基表已有同名可空列时本项幂等跳过）",
	},
	{
		Table: "request_logs", Column: "upstream_status",
		DDL: "int(11) NOT NULL DEFAULT '0' COMMENT '上游返回 HTTP 状态（独立于 status_code）'",
		Why: "区分客户端看到的改写状态码与上游真实状态码",
	},
	{
		Table: "request_logs", Column: "retry_count",
		DDL: "int(11) NOT NULL DEFAULT '0' COMMENT '上游重试次数（尝试数-1）'",
		Why: "定位重试风暴与故障转移频率",
	},
	{
		Table: "request_logs", Column: "error_reason",
		DDL: "varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '归一化错误原因'",
		Why: "错误诊断按分类聚合，缺列只能按原始错误文案模糊匹配",
	},
	{
		Table: "request_logs", Column: "concurrency_at_start",
		DDL: "int(11) NOT NULL DEFAULT '0' COMMENT '请求开始时的并发数'",
		Why: "并发量与延迟/错误率的相关性分析",
	},
}

// schemaIndexesObservability request_logs 指标查询索引
var schemaIndexesObservability = []schemaIndex{
	{
		Table: "request_logs", Name: "idx_model_time",
		SQL: "CREATE INDEX `idx_model_time` ON `request_logs` (`model`, `created_at`)",
		Why: "按模型 + 时间范围统计指标/分位数，缺索引会全表扫大表",
	},
	{
		Table: "request_logs", Name: "idx_source_time",
		SQL: "CREATE INDEX `idx_source_time` ON `request_logs` (`source_id`, `created_at`)",
		Why: "按供应商/渠道 + 时间范围统计成功率与延迟",
	},
}

// schemaMigrationObservabilityTables 阶段 8 新增 6 张表（IF NOT EXISTS 幂等）
var schemaMigrationObservabilityTables = []string{
	"CREATE TABLE IF NOT EXISTS `metrics_minute` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `minute` datetime NOT NULL COMMENT '分钟桶（站点时区）'," +
		"  `model` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `source_id` int(10) unsigned NOT NULL DEFAULT '0'," +
		"  `source_key_id` int(10) unsigned NOT NULL DEFAULT '0'," +
		"  `user_id` int(10) unsigned NOT NULL DEFAULT '0'," +
		"  `protocol` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `total` int(11) NOT NULL DEFAULT '0'," +
		"  `ok` int(11) NOT NULL DEFAULT '0'," +
		"  `fail` int(11) NOT NULL DEFAULT '0'," +
		"  `latency_sum_ms` bigint(20) NOT NULL DEFAULT '0'," +
		"  `ttft_sum_ms` bigint(20) NOT NULL DEFAULT '0'," +
		"  `ttft_count` int(11) NOT NULL DEFAULT '0'," +
		"  `prompt_tokens` bigint(20) NOT NULL DEFAULT '0'," +
		"  `completion_tokens` bigint(20) NOT NULL DEFAULT '0'," +
		"  `cached_tokens` bigint(20) NOT NULL DEFAULT '0'," +
		"  `cost` decimal(14,6) NOT NULL DEFAULT '0.000000'," +
		"  `max_concurrency` int(11) NOT NULL DEFAULT '0'," +
		"  `avg_concurrency` decimal(10,2) NOT NULL DEFAULT '0.00'," +
		"  `histogram` text COLLATE utf8mb4_unicode_ci COMMENT '延迟直方图分桶计数 JSON'," +
		"  PRIMARY KEY (`id`)," +
		"  UNIQUE KEY `uk_dim_minute` (`minute`,`model`,`source_id`,`source_key_id`,`user_id`,`protocol`)," +
		"  KEY `idx_minute` (`minute`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='分钟级请求指标'",

	"CREATE TABLE IF NOT EXISTS `metrics_hourly` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `hour` datetime NOT NULL COMMENT '小时桶（站点时区）'," +
		"  `model` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `source_id` int(10) unsigned NOT NULL DEFAULT '0'," +
		"  `source_key_id` int(10) unsigned NOT NULL DEFAULT '0'," +
		"  `user_id` int(10) unsigned NOT NULL DEFAULT '0'," +
		"  `protocol` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `total` int(11) NOT NULL DEFAULT '0'," +
		"  `ok` int(11) NOT NULL DEFAULT '0'," +
		"  `fail` int(11) NOT NULL DEFAULT '0'," +
		"  `latency_sum_ms` bigint(20) NOT NULL DEFAULT '0'," +
		"  `ttft_sum_ms` bigint(20) NOT NULL DEFAULT '0'," +
		"  `ttft_count` int(11) NOT NULL DEFAULT '0'," +
		"  `prompt_tokens` bigint(20) NOT NULL DEFAULT '0'," +
		"  `completion_tokens` bigint(20) NOT NULL DEFAULT '0'," +
		"  `cached_tokens` bigint(20) NOT NULL DEFAULT '0'," +
		"  `cost` decimal(14,6) NOT NULL DEFAULT '0.000000'," +
		"  `max_concurrency` int(11) NOT NULL DEFAULT '0'," +
		"  `avg_concurrency` decimal(10,2) NOT NULL DEFAULT '0.00'," +
		"  `histogram` text COLLATE utf8mb4_unicode_ci COMMENT '延迟直方图分桶计数 JSON'," +
		"  PRIMARY KEY (`id`)," +
		"  UNIQUE KEY `uk_dim_hour` (`hour`,`model`,`source_id`,`source_key_id`,`user_id`,`protocol`)," +
		"  KEY `idx_hour` (`hour`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='小时级请求指标'",

	"CREATE TABLE IF NOT EXISTS `metrics_daily` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `day` date NOT NULL COMMENT '日桶（站点时区）'," +
		"  `model` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `source_id` int(10) unsigned NOT NULL DEFAULT '0'," +
		"  `source_key_id` int(10) unsigned NOT NULL DEFAULT '0'," +
		"  `user_id` int(10) unsigned NOT NULL DEFAULT '0'," +
		"  `protocol` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `total` int(11) NOT NULL DEFAULT '0'," +
		"  `ok` int(11) NOT NULL DEFAULT '0'," +
		"  `fail` int(11) NOT NULL DEFAULT '0'," +
		"  `latency_sum_ms` bigint(20) NOT NULL DEFAULT '0'," +
		"  `ttft_sum_ms` bigint(20) NOT NULL DEFAULT '0'," +
		"  `ttft_count` int(11) NOT NULL DEFAULT '0'," +
		"  `prompt_tokens` bigint(20) NOT NULL DEFAULT '0'," +
		"  `completion_tokens` bigint(20) NOT NULL DEFAULT '0'," +
		"  `cached_tokens` bigint(20) NOT NULL DEFAULT '0'," +
		"  `cost` decimal(14,6) NOT NULL DEFAULT '0.000000'," +
		"  `max_concurrency` int(11) NOT NULL DEFAULT '0'," +
		"  `avg_concurrency` decimal(10,2) NOT NULL DEFAULT '0.00'," +
		"  `histogram` text COLLATE utf8mb4_unicode_ci COMMENT '延迟直方图分桶计数 JSON'," +
		"  PRIMARY KEY (`id`)," +
		"  UNIQUE KEY `uk_dim_day` (`day`,`model`,`source_id`,`source_key_id`,`user_id`,`protocol`)," +
		"  KEY `idx_day` (`day`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='日级请求指标'",

	"CREATE TABLE IF NOT EXISTS `alert_rules` (" +
		"  `id` int(10) unsigned NOT NULL AUTO_INCREMENT," +
		"  `name` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL," +
		"  `metric` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '如 error_rate / p95_ms / provider_fail_rate / billing_anomaly / payload_degraded'," +
		"  `dimension` varchar(128) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '筛选维度 JSON，如 {\"source_id\":3}'," +
		"  `operator` varchar(8) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT 'gt/gte/lt/lte'," +
		"  `threshold` decimal(14,4) NOT NULL," +
		"  `window_sec` int(11) NOT NULL DEFAULT '300'," +
		"  `for_sec` int(11) NOT NULL DEFAULT '60' COMMENT '持续满足多久才触发'," +
		"  `severity` tinyint(4) NOT NULL DEFAULT '2'," +
		"  `enabled` tinyint(4) NOT NULL DEFAULT '1'," +
		"  `cooldown_sec` int(11) NOT NULL DEFAULT '600' COMMENT '重复告警抑制间隔'," +
		"  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"  PRIMARY KEY (`id`)," +
		"  KEY `idx_enabled` (`enabled`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='告警规则'",

	"CREATE TABLE IF NOT EXISTS `alerts` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `rule_id` int(10) unsigned NOT NULL," +
		"  `fingerprint` varchar(128) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '规则+维度指纹，用于去重/恢复'," +
		"  `status` tinyint(4) NOT NULL DEFAULT '0' COMMENT '0=firing 1=ack 2=resolved'," +
		"  `severity` tinyint(4) NOT NULL DEFAULT '2'," +
		"  `value` decimal(14,4) NOT NULL DEFAULT '0'," +
		"  `threshold` decimal(14,4) NOT NULL DEFAULT '0'," +
		"  `summary` varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `detail` text COLLATE utf8mb4_unicode_ci COMMENT '脱敏上下文 JSON'," +
		"  `sample_request_id` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `fired_at` datetime NOT NULL," +
		"  `acked_by` int(10) unsigned DEFAULT NULL," +
		"  `acked_at` datetime DEFAULT NULL," +
		"  `resolved_at` datetime DEFAULT NULL," +
		"  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"  PRIMARY KEY (`id`)," +
		"  KEY `idx_status_time` (`status`,`fired_at`)," +
		"  KEY `idx_fingerprint` (`fingerprint`,`status`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='告警事件'",

	"CREATE TABLE IF NOT EXISTS `log_archive_index` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `archive_type` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT 'request_logs / payload / debug_log'," +
		"  `period_start` datetime NOT NULL," +
		"  `period_end` datetime NOT NULL," +
		"  `path` varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '归档文件相对路径'," +
		"  `rows` bigint(20) NOT NULL DEFAULT '0'," +
		"  `bytes` bigint(20) NOT NULL DEFAULT '0'," +
		"  `checksum` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `status` tinyint(4) NOT NULL DEFAULT '1' COMMENT '1=完成 0=失败'," +
		"  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"  PRIMARY KEY (`id`)," +
		"  KEY `idx_type_period` (`archive_type`,`period_start`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='日志归档索引'",
}

func init() {
	schemaMigrationTables = append(schemaMigrationTables, schemaMigrationObservabilityTables...)
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsObservabilityCols...)
	schemaMigrationIndexes = append(schemaMigrationIndexes, schemaIndexesObservability...)
}
