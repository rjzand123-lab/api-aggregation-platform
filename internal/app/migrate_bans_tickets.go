// API 权限暂停 + 工单系统建表（2026-12-09）。
//
// ## 为什么不再封账号
//
// 2026-12-09 的误伤暴露了「命中即 users.enabled=0」的问题：用户连登录都进不去，
// 看不到原因、也没法申诉。现在改成只暂停 **API 权限**：
//
//   - 不能调用 /v1（AuthBearer 拒绝）
//   - 不能新建密钥（key_create 拒绝）
//   - 但仍可登录用户中心、看违规原因、提交工单
//
// 状态放独立表而不是 users.enabled：账号启停是管理员的人事决定，
// 内容安全是另一件事，两者的解除条件完全不同（前者人工，后者走工单）。
//
// ## 工单
//
// tickets 存主单，ticket_messages 存往来消息。tickets.moderation_ref 指向
// 违规留证里的请求体文件名，管理员在工单详情里可以直接打开对应的原始请求。
package app

// schemaMigrationBanTicketTables API 暂停 + 工单三张表
var schemaMigrationBanTicketTables = []string{
	"CREATE TABLE IF NOT EXISTS `api_bans` (" +
		"  `user_id` int(10) unsigned NOT NULL COMMENT '被暂停 API 权限的用户'," +
		"  `reason` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '给用户看的原因'," +
		"  `detail` varchar(500) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '内部备注/命中规则'," +
		"  `moderation_ref` varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '违规留证请求体相对路径'," +
		"  `created_at` datetime NOT NULL," +
		"  `lifted_at` datetime DEFAULT NULL COMMENT 'NULL=暂停中'," +
		"  `lifted_by` varchar(50) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '解除人'," +
		"  PRIMARY KEY (`user_id`)," +
		"  KEY `idx_lifted` (`lifted_at`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='API 权限暂停（内容安全）'",

	"CREATE TABLE IF NOT EXISTS `tickets` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `user_id` int(10) unsigned NOT NULL," +
		"  `subject` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL," +
		"  `category` varchar(24) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'appeal' COMMENT 'appeal=申诉 other=其他'," +
		"  `status` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'open' COMMENT 'open/processing/closed'," +
		"  `moderation_ref` varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '关联的违规请求体路径'," +
		"  `created_at` datetime NOT NULL," +
		"  `updated_at` datetime NOT NULL," +
		"  PRIMARY KEY (`id`)," +
		"  KEY `idx_user` (`user_id`,`id`)," +
		"  KEY `idx_status` (`status`,`id`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='用户工单'",

	"CREATE TABLE IF NOT EXISTS `ticket_messages` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `ticket_id` bigint(20) unsigned NOT NULL," +
		"  `author_id` int(10) unsigned NOT NULL DEFAULT 0 COMMENT '0=管理员'," +
		"  `author_name` varchar(50) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `is_admin` tinyint(4) NOT NULL DEFAULT 0," +
		"  `content` text COLLATE utf8mb4_unicode_ci NOT NULL," +
		"  `created_at` datetime NOT NULL," +
		"  PRIMARY KEY (`id`)," +
		"  KEY `idx_ticket` (`ticket_id`,`id`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='工单消息'",
}
