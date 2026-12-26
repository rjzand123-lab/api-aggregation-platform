// 阶段 7：后台 RBAC 表与 admins.role_id 列迁移（幂等，DDL 见 docs/plan/phases/p7-security.md §3.1）。
// 表进 schemaMigrationTables，列进 schemaMigrationsCore，由 init 追加。
package app

// SchemaMigrationRBACTables 阶段 7 RBAC 两张新表
//
// 内置角色（super_admin/operator/finance/readonly）由种子 Upsert 写入，
// 不在建表语句里写 INSERT：迁移可能跨进程并发执行，种子按 code 幂等 upsert。
var SchemaMigrationRBACTables = []string{
	"CREATE TABLE IF NOT EXISTS `admin_roles` (" +
		"  `id` int(10) unsigned NOT NULL AUTO_INCREMENT," +
		"  `name` varchar(50) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '展示名'," +
		"  `code` varchar(50) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT 'super_admin / operator / finance / readonly 等'," +
		"  `remark` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `is_system` tinyint(4) NOT NULL DEFAULT '0' COMMENT '系统内置角色不可删'," +
		"  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP," +
		"  PRIMARY KEY (`id`)," +
		"  UNIQUE KEY `uk_code` (`code`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='后台角色'",

	"CREATE TABLE IF NOT EXISTS `admin_role_permissions` (" +
		"  `role_id` int(10) unsigned NOT NULL," +
		"  `perm` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '如 users:read / keys:write / settings:write'," +
		"  PRIMARY KEY (`role_id`,`perm`)," +
		"  KEY `idx_perm` (`perm`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='角色权限点'",
}

// schemaMigrationRBACCols 阶段 7 RBAC 补列（admins.role_id）
var schemaMigrationRBACCols = []schemaColumn{
	{
		Table: "admins", Column: "role_id",
		DDL: "int(10) unsigned DEFAULT NULL COMMENT 'admin_roles.id；NULL=超管（兼容存量管理员）'",
		Why: "管理员需要绑定到角色，权限判断由角色权限点驱动；NULL 兼容存量管理员并保留超管兜底",
	},
}

func init() {
	schemaMigrationTables = append(schemaMigrationTables, SchemaMigrationRBACTables...)
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationRBACCols...)
}
