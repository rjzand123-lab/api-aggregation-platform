// 用户个人中心字段的增量迁移：昵称、绑定邮箱、邮箱验证标记。
package app

// schemaMigrationsProfile 用户资料列清单
var schemaMigrationsProfile = []schemaColumn{
	{
		Table: "users", Column: "nickname",
		DDL: "varchar(50) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '用户自定义显示昵称，空=显示用户名'",
		Why: "个人中心改昵称与页面顶栏显示；缺列时保存昵称会失败",
	},
	{
		Table: "users", Column: "email",
		DDL: "varchar(255) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '绑定邮箱（小写），NULL=未绑定'",
		Why: "个人中心绑定邮箱；缺列时无法保存",
	},
	{
		Table: "users", Column: "email_verified",
		DDL: "tinyint(4) NOT NULL DEFAULT '0' COMMENT '邮箱是否已验证：0未验证 1已验证（预留登录系统对接）'",
		Why: "预留邮箱验证状态，供后续登录系统接入后回写",
	},
}

// schemaIndexesProfile 邮箱唯一索引：允许多个 NULL，空邮箱不冲突
var schemaIndexesProfile = []schemaIndex{
	{
		Table: "users", Name: "uk_email",
		SQL:    "CREATE UNIQUE INDEX `uk_email` ON `users` (`email`)",
		Why:    "同一个邮箱不能被两个账号绑定",
		Unique: true,
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsProfile...)
	schemaMigrationIndexes = append(schemaMigrationIndexes, schemaIndexesProfile...)
}
