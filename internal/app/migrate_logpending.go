// request_logs 的「进行中」占位行列迁移（status=2）。
//
// 所有统计与筛选都必须排除 status=2（它稍后会被改成 0/1，计入即重复计数）；
// 判据统一写 `status <> 2`，不要写 `= 1 OR = 0`。
package app

// schemaMigrationsLogPending 进行中占位行需要的列与索引
var schemaMigrationsLogPending = []schemaColumn{
	{
		Table: "request_logs", Column: "pending_at",
		DDL: "datetime(3) DEFAULT NULL COMMENT '占位行写入时刻（进行中）；完成后保留，用于算排队耗时'",
		Why: "进行中行没有任何时间点时无法判断它挂了多久，清理僵尸行也会误删刚进来的",
	},
}

// schemaIndexesLogPending 进行中行的清理走 pending_at 索引（僵尸行扫描）
var schemaIndexesLogPending = []schemaIndex{
	{
		Table: "request_logs", Name: "idx_pending",
		SQL: "CREATE INDEX idx_pending ON request_logs (status, pending_at)",
		Why: "清理卡死的进行中行要按 status+pending_at 扫，没索引会全表扫大日志表",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsLogPending...)
	schemaMigrationIndexes = append(schemaMigrationIndexes, schemaIndexesLogPending...)
}
