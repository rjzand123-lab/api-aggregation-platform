// source_key_owners 的 status 前导索引（审查 07 中项 14）。
//
// SweepRevokedContribKeys 每分钟按 status=1 扫描本表；当前只有 idx_owner
// (owner_user_id,status) 与 idx_source (source_id,status)，没有以 status
// 打头的索引，扫全表。补 idx_status 让每分钟的那次扫描走索引。
//
// 幂等：schemaIndex 由 migrate_part3.go 的 RunMigrations 先查 information_schema
// 再建，重复执行安全。表结构定义在 migrate_contrib.go（这里只补索引）。
package app

// schemaIndexesContrib 贡献归属表的补充索引
var schemaIndexesContrib = []schemaIndex{
	{
		Table: "source_key_owners", Name: "idx_status",
		SQL: "CREATE INDEX `idx_status` ON `source_key_owners` (`status`)",
		Why: "SweepRevokedContribKeys 每分钟按 status=1 扫描，缺 status 前导索引会全表扫",
	},
}

func init() {
	schemaMigrationIndexes = append(schemaMigrationIndexes, schemaIndexesContrib...)
}
