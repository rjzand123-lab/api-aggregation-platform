// 阶段 3 既有表补列与索引清单（只增列，带默认值/NULL，向后兼容）。
//
// api_sources / source_keys / request_logs 的新列进 schemaMigrationsCore，
// 3 个新索引进 schemaMigrationIndexes，由 init 追加；DDL 依据 p3-model-provider.md §4.4。
// 详细决策记录已移入知识库与提交说明。
package app

// schemaMigrationsP3Core 阶段 3 补列清单：供应商归属、账号限额与日志快照引用
var schemaMigrationsP3Core = []schemaColumn{
	{
		Table: "api_sources", Column: "provider_id",
		DDL: "int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'providers.id，0=未归属'",
		Why: "渠道需要归属供应商；0=未归属，回填后应无 0 行",
	},
	{
		Table: "api_sources", Column: "weight",
		DDL: "int(11) NOT NULL DEFAULT '100' COMMENT '调度权重（阶段 4 消费；0=不参与加权）'",
		Why: "渠道级调度权重需要落库，阶段 4 调度读取",
	},
	{
		Table: "api_sources", Column: "connect_timeout_ms",
		DDL: "int(11) NOT NULL DEFAULT '0' COMMENT '连接超时毫秒，0=跟随全局'",
		Why: "渠道级连接超时配置，0=跟随全局",
	},
	{
		Table: "api_sources", Column: "max_conns",
		DDL: "int(11) NOT NULL DEFAULT '0' COMMENT '渠道级最大并发连接，0=不限'",
		Why: "渠道级并发上限配置，0=不限",
	},
	{
		Table: "api_sources", Column: "status_reason",
		DDL: "varchar(120) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '停用原因（审计）'",
		Why: "停用渠道需要留停用原因，便于审计",
	},
	{
		Table: "api_sources", Column: "disabled_at",
		DDL: "datetime DEFAULT NULL COMMENT '最近一次被停用时间'",
		Why: "停用时间留痕，配合停用原因审计",
	},
	{
		Table: "api_sources", Column: "model_map_capability",
		DDL: "text COLLATE utf8mb4_unicode_ci COMMENT 'model_map 的能力归属覆盖 JSON {源内模型: 能力归属模型}'",
		Why: "修复 A6：代码读取 model_map_capability 但库里无列，显式覆盖永远不生效",
	},
	{
		Table: "source_keys", Column: "account_key",
		DDL: "varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '账号稳定标识（RelayAccountKey 持久化），空=待回填'",
		Why: "账号身份需要从账号行直接查询，不再每次从明文派生",
	},
	{
		Table: "source_keys", Column: "weight",
		DDL: "int(11) NOT NULL DEFAULT '100' COMMENT '账号权重（阶段 4 消费）'",
		Why: "账号级调度权重落库，阶段 4 消费",
	},
	{
		Table: "source_keys", Column: "max_concurrency",
		DDL: "int(11) DEFAULT NULL COMMENT '最大并发；NULL=不限，0=禁止（等价停用）'",
		Why: "账号级并发上限；NULL=不限，0=禁止",
	},
	{
		Table: "source_keys", Column: "rpm_limit",
		DDL: "int(11) DEFAULT NULL COMMENT '每分钟请求上限；NULL=不限'",
		Why: "账号级每分钟请求上限；NULL=不限",
	},
	{
		Table: "source_keys", Column: "tpm_limit",
		DDL: "int(11) DEFAULT NULL COMMENT '每分钟 token 上限；NULL=不限'",
		Why: "账号级每分钟 token 上限；NULL=不限",
	},
	{
		Table: "source_keys", Column: "expires_at",
		DDL: "datetime DEFAULT NULL COMMENT '账号凭据有效期；NULL=永不过期'",
		Why: "账号凭据有效期；NULL=永不过期",
	},
	{
		Table: "source_keys", Column: "status_reason",
		DDL: "varchar(120) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '停用/冷却原因（审计用，热路径仍看 Redis）'",
		Why: "账号停用/冷却原因留痕",
	},
	{
		Table: "source_keys", Column: "last_error_at",
		DDL: "datetime DEFAULT NULL COMMENT '最近一次上游错误时间'",
		Why: "账号最近上游错误时间留痕",
	},
	{
		Table: "source_keys", Column: "last_error_code",
		DDL: "varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '最近一次上游错误码/类别'",
		Why: "账号最近上游错误码留痕",
	},
	{
		Table: "request_logs", Column: "capability_snapshot_id",
		DDL: "int(10) unsigned DEFAULT NULL COMMENT 'model_capability_snapshots.id'",
		Why: "请求记录引用能力快照，追溯当时约束",
	},
	{
		Table: "request_logs", Column: "upstream_model_version",
		DDL: "varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '上游模型版本（若已知）'",
		Why: "请求记录留存上游模型版本",
	},
}

// schemaIndexesP3 阶段 3 新增索引：供应商归属、账号查找、凭据到期
var schemaIndexesP3 = []schemaIndex{
	{
		Table: "api_sources", Name: "idx_provider",
		SQL: "CREATE INDEX `idx_provider` ON `api_sources` (`provider_id`)",
		Why: "按供应商查渠道、供应商停用级联时需要索引",
	},
	{
		Table: "source_keys", Name: "idx_source_account",
		SQL: "CREATE INDEX `idx_source_account` ON `source_keys` (`source_id`, `account_key`)",
		Why: "按 (source_id, account_key) 关联账号态与账号行",
	},
	{
		Table: "source_keys", Name: "idx_expires",
		SQL: "CREATE INDEX `idx_expires` ON `source_keys` (`expires_at`)",
		Why: "扫描即将过期/已过期凭据时需要索引",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsP3Core...)
	schemaMigrationIndexes = append(schemaMigrationIndexes, schemaIndexesP3...)
}
