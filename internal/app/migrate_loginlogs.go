// 登录日志建表迁移（2026-12-15）：用户端与管理端每次登录尝试落一行。
package app

// schemaMigrationLoginLogTables login_logs 建表清单
var schemaMigrationLoginLogTables = []string{
	"CREATE TABLE IF NOT EXISTS `login_logs` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `user_id` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'users.id；管理员登录为 0'," +
		"  `username` varchar(50) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '尝试登录的用户名'," +
		"  `kind` varchar(8) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'user' COMMENT 'user/admin'," +
		"  `success` tinyint(4) NOT NULL DEFAULT '0' COMMENT '1=成功 0=失败'," +
		"  `reason` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '失败原因：bad_cred/locked/disabled/db_error'," +
		"  `client_ip` varchar(45) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '最终认定 IP'," +
		"  `client_ip_direct` varchar(45) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '直连来源地址'," +
		"  `client_ip_forwarded` varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '代理头原始声明（截断保存）'," +
		"  `ip_via` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '认定方式：direct/x-real-ip/frp-xff/cloudflare/cdn-header'," +
		"  `created_at` datetime NOT NULL," +
		"  PRIMARY KEY (`id`)," +
		"  KEY `idx_user_id` (`user_id`,`id`)," +
		"  KEY `idx_created` (`created_at`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='登录日志（成功与失败）'",
}

func init() {
	schemaMigrationTables = append(schemaMigrationTables, schemaMigrationLoginLogTables...)
}