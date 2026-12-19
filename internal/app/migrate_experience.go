// 判定经验库建表（2026-12-12）。与 migrate.go 的「只新增」边界一致。
//
// 存的是判定过的结构指纹：放行样本用于复用，违规样本用于后台发现新写法。
package app

// schemaMigrationExperienceTables 判定经验库
var schemaMigrationExperienceTables = []string{
	"CREATE TABLE IF NOT EXISTS `moderation_experience` (" +
		"`id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT," +
		"`fingerprint` CHAR(64) NOT NULL COMMENT '结构指纹'," +
		"`verdict` VARCHAR(16) NOT NULL DEFAULT 'pass' COMMENT 'pass/block'," +
		"`hits` INT NOT NULL DEFAULT 1 COMMENT '同结构出现次数'," +
		"`sample` TEXT NULL COMMENT '首次样本，截断保留'," +
		"`reason` VARCHAR(255) NOT NULL DEFAULT '' COMMENT '违规原因'," +
		"`created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"`updated_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP," +
		"PRIMARY KEY (`id`), UNIQUE KEY `uk_fp` (`fingerprint`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='判定经验库'",
}

// schemaMigrationsExperience 给已存在的旧表补 reason 列
var schemaMigrationsExperience = []schemaColumn{
	{
		Table: "moderation_experience", Column: "reason",
		DDL: "VARCHAR(255) NOT NULL DEFAULT '' COMMENT '违规原因'",
		Why: "后台列出违规样本时需要知道为什么判违规",
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsExperience...)
}
