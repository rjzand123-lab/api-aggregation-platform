// 阶段 6 request_logs 计费账单列迁移（p6 §3.2「request_logs 新增列」），全部可空/带默认值，向后兼容。
// 列：price_snapshot_id / computed_cost_u / charged_u bigint NULL；billing_status varchar(16) NULL（pending/held/settled/released/failed/reversed）；
// hold_id / plan_consumption_id bigint NULL；idempotency_key varchar(128) NULL；settle_at datetime NULL；
// no_usage tinyint(1) NOT NULL DEFAULT '0'（上游无 usage → 按估算计费）；estimated_fields varchar(64) 默认空串（被估算补上的字段）。
// 挂载：init() 把列清单追加进 schemaMigrationsCore、索引进 schemaMigrationIndexes，RunMigrations 逐条 columnExists 检查后 ADD COLUMN（幂等）；本文件不改 migrate.go。详见 ADR 0006 §12。
package app

// schemaMigrationsBillingV2LogCols 阶段 6 request_logs 计费账单补列清单
var schemaMigrationsBillingV2LogCols = []schemaColumn{
	{
		Table: "request_logs", Column: "price_snapshot_id",
		DDL: "bigint(20) unsigned DEFAULT NULL COMMENT 'price_snapshots.id（本次请求冻结的价格快照）'",
		Why: "请求日志关联价格快照；对账与账单展示要按快照回查，快照缺失属异常",
	},
	{
		Table: "request_logs", Column: "computed_cost_u",
		DDL: "bigint(20) DEFAULT NULL COMMENT '按价格快照计算的费用（µ 元，1 元=1_000_000）'",
		Why: "终态决策算出的金额必须落库，供对账与用户账单核对",
	},
	{
		Table: "request_logs", Column: "charged_u",
		DDL: "bigint(20) DEFAULT NULL COMMENT '实际入账金额（µ 元）'",
		Why: "实际扣费金额（含免费/封顶/估算），与 computed_cost_u 分开便于对账",
	},
	{
		Table: "request_logs", Column: "billing_status",
		DDL: "varchar(16) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT 'pending|held|settled|released|failed|reversed'",
		Why: "终态计费状态；failed 由 Worker 补偿，released 表示未产生内容释放预扣",
	},
	{
		Table: "request_logs", Column: "hold_id",
		DDL: "bigint(20) unsigned DEFAULT NULL COMMENT 'holds.id（预扣单）'",
		Why: "请求日志关联预扣单，崩溃恢复与对账按此回查",
	},
	{
		Table: "request_logs", Column: "plan_consumption_id",
		DDL: "bigint(20) unsigned DEFAULT NULL COMMENT 'token_plan_consumptions.id'",
		Why: "TokenPlan 通道的逐笔消费明细关联",
	},
	{
		Table: "request_logs", Column: "idempotency_key",
		DDL: "varchar(128) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '请求级幂等键（settle:<request_id>）'",
		Why: "结算幂等的来源；重复回调靠它去重",
	},
	{
		Table: "request_logs", Column: "settle_at",
		DDL: "datetime DEFAULT NULL COMMENT '结算完成时间'",
		Why: "结算时间留痕，便于对账与超时补偿判定",
	},
	{
		Table: "request_logs", Column: "no_usage",
		DDL: "tinyint(1) NOT NULL DEFAULT '0' COMMENT '1=上游无 usage，按估算计费（账单标估算）'",
		Why: "无 usage 按估算计费必须可识别；对账监控 no_usage 比例",
	},
	{
		Table: "request_logs", Column: "estimated_fields",
		DDL: "varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '被估算补上的字段（prompt,completion）'",
		Why: "部分 Usage 的缺项估算留痕（§4.2 部分 Usage 规则）",
	},
}

// schemaIndexesBillingV2LogCols 阶段 6 request_logs 账单查询索引
var schemaIndexesBillingV2LogCols = []schemaIndex{
	{
		Table: "request_logs", Name: "idx_billing_status_settle_at",
		SQL: "CREATE INDEX `idx_billing_status_settle_at` ON `request_logs` (`billing_status`, `settle_at`)",
		Why: "Worker 补偿/对账按 billing_status='failed' 扫描，按 settle_at 排序",
	},
	{
		Table: "request_logs", Name: "idx_hold_id",
		SQL: "CREATE INDEX `idx_hold_id` ON `request_logs` (`hold_id`)",
		Why: "按预扣单回查请求日志（崩溃恢复与对账）",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsBillingV2LogCols...)
	schemaMigrationIndexes = append(schemaMigrationIndexes, schemaIndexesBillingV2LogCols...)
}
