// 阶段 4 既有表补列与索引清单（只增列，带默认值/NULL，向后兼容）。
//
// request_logs / source_keys / api_sources 的新列进 schemaMigrationsCore，
// 会话查询索引进 schemaMigrationIndexes，由 init 追加；DDL 依据 p4-scheduler-session.md §4.3。
// 详细决策记录已移入知识库与提交说明。
package app

// schemaMigrationsP4Core 阶段 4 补列清单：调度决策引用、会话 ID、账号/源冷却留痕
var schemaMigrationsP4Core = []schemaColumn{
	{
		Table: "request_logs", Column: "dispatch_decision_id",
		DDL: "bigint(20) unsigned DEFAULT NULL COMMENT 'dispatch_decisions.id'",
		Why: "请求记录回查调度决策（审计可追溯）",
	},
	{
		Table: "request_logs", Column: "session_id",
		DDL: "varchar(191) NOT NULL DEFAULT '' COMMENT '归一化会话 ID'",
		Why: "请求记录留存归一化会话 ID，便于按会话排查",
	},
	{
		Table: "request_logs", Column: "dispatch_strategy",
		DDL: "varchar(64) NOT NULL DEFAULT '' COMMENT '最终生效策略链（逗号分隔）'",
		Why: "请求记录留存生效策略，便于对账",
	},
	{
		Table: "source_keys", Column: "cooldown_until",
		DDL: "datetime DEFAULT NULL COMMENT '账号冷却到期（Redis 为主，此列留痕/展示）'",
		Why: "账号冷却到期时间留痕，管理端展示",
	},
	{
		Table: "source_keys", Column: "cooldown_reason",
		DDL: "varchar(120) NOT NULL DEFAULT '' COMMENT '账号冷却原因'",
		Why: "账号冷却原因留痕",
	},
	{
		Table: "source_keys", Column: "cooldown_hits",
		DDL: "int(11) NOT NULL DEFAULT '0' COMMENT '账号冷却命中次数'",
		Why: "账号冷却命中次数统计",
	},
	{
		Table: "api_sources", Column: "consecutive_fail",
		DDL: "int(11) NOT NULL DEFAULT '0' COMMENT '源连续失败次数'",
		Why: "源连续失败次数留痕，供冷却/熔断展示",
	},
	{
		Table: "api_sources", Column: "cooldown_hits",
		DDL: "int(11) NOT NULL DEFAULT '0' COMMENT '源冷却命中次数'",
		Why: "源冷却命中次数统计",
	},
}

// schemaIndexesP4 阶段 4 新增索引：按会话查请求日志
var schemaIndexesP4 = []schemaIndex{
	{
		Table: "request_logs", Name: "idx_session_id",
		SQL: "CREATE INDEX `idx_session_id` ON `request_logs` (`session_id`)",
		Why: "按会话查请求日志（调度审计/会话排查）需要索引",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsP4Core...)
	schemaMigrationIndexes = append(schemaMigrationIndexes, schemaIndexesP4...)
}
