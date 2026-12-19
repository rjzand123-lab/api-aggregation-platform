// 签到惩罚事件表迁移：每次伪造失败/成功/管理员解除各落一行，作为证据与状态来源。
package app

var schemaMigrationCheckinPenaltyTables = []string{
	"CREATE TABLE IF NOT EXISTS `checkin_penalty_events` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `user_id` int(10) unsigned NOT NULL," +
		"  `kind` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'fail' COMMENT 'fail=伪造失败 lift=管理员解除 success=签到成功清零'," +
		"  `reason` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '失败原因代码'," +
		"  `fail_count` int(11) NOT NULL DEFAULT '0' COMMENT '累计失败次数'," +
		"  `block_until` datetime DEFAULT NULL COMMENT '禁用截止时间；NULL=未禁用'," +
		"  `permanent` tinyint(4) NOT NULL DEFAULT '0' COMMENT '1=永久禁用（翻倍超过100年）'," +
		"  `ip` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `ua` varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `operator` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '管理员解除时的操作人'," +
		"  `created_at` datetime NOT NULL," +
		"  PRIMARY KEY (`id`)," +
		"  KEY `idx_user_id` (`user_id`,`id`)," +
		"  KEY `idx_created` (`created_at`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='签到惩罚事件（证据留痕）'",
}

func init() {
	schemaMigrationTables = append(schemaMigrationTables, schemaMigrationCheckinPenaltyTables...)
}
