// 判定经验库建表（2026-12-12）。与 migrate.go 的「只新增」边界一致。
//
// 存的是「AI 判过、确认放行」的结构指纹，下次同结构直接放行不再问 AI。
// 只缓存放行结论：拦错了会误封真实用户且无处申诉，放行错了顶多漏一次。
package app

// schemaMigrationExperienceTables 判定经验库
var schemaMigrationExperienceTables = []string{
	"CREATE TABLE IF NOT EXISTS `moderation_experience` (" +
		"`id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT," +
		"`fingerprint` CHAR(64) NOT NULL COMMENT '结构指纹'," +
		"`verdict` VARCHAR(16) NOT NULL DEFAULT 'pass' COMMENT '只存 pass'," +
		"`hits` INT NOT NULL DEFAULT 1 COMMENT '同结构确认放行次数'," +
		"`sample` TEXT NULL COMMENT '首次样本，截断保留'," +
		"`created_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP," +
		"`updated_at` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP," +
		"PRIMARY KEY (`id`), UNIQUE KEY `uk_fp` (`fingerprint`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='判定经验库'",
}
