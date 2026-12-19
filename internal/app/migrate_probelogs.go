// 探测记录建表迁移（2026-12-19）：自动探测的每次结果落一行，供后台查看。
package app

// schemaMigrationProbeLogTables probe_logs 建表清单
var schemaMigrationProbeLogTables = []string{
	"CREATE TABLE IF NOT EXISTS `probe_logs` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `kind` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT 'input_budget/thinking/max_output/relay_effort'," +
		"  `source_id` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'api_sources.id'," +
		"  `source_name` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '源名称快照'," +
		"  `model` varchar(191) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '模型ID'," +
		"  `ok` tinyint(4) NOT NULL DEFAULT '0' COMMENT '1=得出可用结论 0=未得出结论'," +
		"  `tokens` int(11) NOT NULL DEFAULT '0' COMMENT '探测出的输入预算 token（无则0）'," +
		"  `steps` int(11) NOT NULL DEFAULT '0' COMMENT '实际发送请求次数'," +
		"  `note` varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '过程说明'," +
		"  `created_at` datetime NOT NULL," +
		"  PRIMARY KEY (`id`)," +
		"  KEY `idx_created` (`created_at`)," +
		"  KEY `idx_kind` (`kind`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='自动探测记录'",
}

func init() {
	schemaMigrationTables = append(schemaMigrationTables, schemaMigrationProbeLogTables...)
}
