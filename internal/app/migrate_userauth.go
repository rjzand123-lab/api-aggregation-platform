// 本地用户系统（对齐 88 认证平台接口）的增量迁移：验证码、访问令牌、应用密钥三张表与用户状态列。
package app

// schemaMigrationUserAuthTables 验证码 / 访问令牌 / 应用密钥
var schemaMigrationUserAuthTables = []string{
	"CREATE TABLE IF NOT EXISTS `user_auth_codes` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `email` varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL," +
		"  `type` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT 'register/login/reset'," +
		"  `code` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL," +
		"  `data` text COLLATE utf8mb4_unicode_ci COMMENT '待注册信息JSON(密码哈希/用户名)'," +
		"  `attempts` int(11) NOT NULL DEFAULT '0'," +
		"  `used` tinyint(4) NOT NULL DEFAULT '0'," +
		"  `expires_at` datetime NOT NULL," +
		"  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"  PRIMARY KEY (`id`)," +
		"  KEY `idx_email_type` (`email`,`type`,`used`,`expires_at`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='用户验证码'",

	"CREATE TABLE IF NOT EXISTS `user_auth_tokens` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `user_id` int(10) unsigned NOT NULL," +
		"  `token_hash` char(64) COLLATE utf8mb4_unicode_ci NOT NULL," +
		"  `expires_at` datetime NOT NULL," +
		"  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"  PRIMARY KEY (`id`)," +
		"  UNIQUE KEY `uk_token_hash` (`token_hash`)," +
		"  KEY `idx_user` (`user_id`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='用户访问令牌'",

	"CREATE TABLE IF NOT EXISTS `app_api_keys` (" +
		"  `id` int(10) unsigned NOT NULL AUTO_INCREMENT," +
		"  `app_id` int(10) unsigned NOT NULL DEFAULT '1'," +
		"  `prefix` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL," +
		"  `secret` text COLLATE utf8mb4_unicode_ci NOT NULL COMMENT 'HMAC密钥(加密存储)'," +
		"  `permissions` text COLLATE utf8mb4_unicode_ci," +
		"  `rate_limit` int(11) NOT NULL DEFAULT '60'," +
		"  `status` tinyint(4) NOT NULL DEFAULT '1'," +
		"  `expires_at` datetime DEFAULT NULL," +
		"  `last_used_at` datetime DEFAULT NULL," +
		"  `rotated_at` datetime DEFAULT NULL," +
		"  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"  PRIMARY KEY (`id`)," +
		"  UNIQUE KEY `uk_prefix` (`prefix`)," +
		"  KEY `idx_app` (`app_id`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='应用API密钥'",
}

var schemaMigrationsUserAuth = []schemaColumn{
	{
		Table: "users", Column: "status",
		DDL: "tinyint(4) NOT NULL DEFAULT '1' COMMENT '1正常 2封禁 0禁用'",
		Why: "本地用户系统需要封禁/禁用状态",
	},
	{
		Table: "users", Column: "ban_reason",
		DDL: "varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '封禁原因'",
		Why: "封禁时给用户看的原因",
	},
	{
		Table: "users", Column: "avatar_url",
		DDL: "varchar(500) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '头像图片地址'",
		Why: "认证接口 set_avatar 与头像举报需要保存头像",
	},
	{
		Table: "users", Column: "avatar_status",
		DDL: "varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '头像状态：approved/pending/rejected'",
		Why: "头像状态展示与举报复审结果",
	},
	{
		Table: "users", Column: "avatar_report_status",
		DDL: "varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '头像举报处理状态'",
		Why: "头像举报列表与处理状态",
	},
	{
		Table: "users", Column: "avatar_report_reason",
		DDL: "varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '头像举报原因'",
		Why: "头像举报原因留痕",
	},
	{
		Table: "users", Column: "avatar_reported_at",
		DDL: "datetime DEFAULT NULL COMMENT '头像举报时间'",
		Why: "头像举报列表展示举报时间",
	},
	{
		Table: "users", Column: "avatar_reason",
		DDL: "varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '头像审核原因'",
		Why: "头像审核结论需要向对接方回显原因",
	},
	{
		Table: "users", Column: "avatar_pending_url",
		DDL: "varchar(500) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '待审头像地址'",
		Why: "待审头像需要保留地址供人工与复审使用",
	},
}

func init() {
	schemaMigrationTables = append(schemaMigrationTables, schemaMigrationUserAuthTables...)
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsUserAuth...)
}
