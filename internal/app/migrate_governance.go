// 迁移版本表与配置版本表（阶段 1）：留痕「这一版库是什么时候由谁迁的」与「配置改过哪几版」。
package app

import (
	"errors"
	"fmt"
	"log"
)

// schemaMigrationGovernanceTables 治理表建表清单：迁移版本 + 配置中心版本
var schemaMigrationGovernanceTables = []string{
	"CREATE TABLE IF NOT EXISTS `schema_migrations` (" +
		"  `version` bigint(20) NOT NULL," +
		"  `name` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `checksum` varchar(128) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `applied_at` datetime NOT NULL," +
		"  PRIMARY KEY (`version`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='已执行的数据库迁移版本'",
	"CREATE TABLE IF NOT EXISTS `config_versions` (" +
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT," +
		"  `scope_type` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `scope_id` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `version` int(11) NOT NULL DEFAULT '0'," +
		"  `value_json` text COLLATE utf8mb4_unicode_ci," +
		"  `changed_by` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT ''," +
		"  `changed_at` datetime NOT NULL," +
		"  `effective_at` datetime DEFAULT NULL," +
		"  `rollback_ref` bigint(20) DEFAULT NULL," +
		"  PRIMARY KEY (`id`)," +
		"  UNIQUE KEY `idx_scope_version` (`scope_type`, `scope_id`, `version`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='配置中心版本（每次修改一条，支持回滚）'",
}

// schemaMigrationsRequestID request_logs 的请求 ID 列：日志与扣费流水互相对齐
var schemaMigrationsRequestID = []schemaColumn{
	{
		Table: "request_logs", Column: "request_id",
		DDL: "varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '请求 ID（入口生成/透传 X-Request-Id，日志与扣费流水关联）'",
		Why: "出问题要按一次请求串起日志和扣费流水；没有请求 ID 只能按时间戳猜",
	},
}

// schemaIndexesRequestID 按请求 ID 反查日志的索引
var schemaIndexesRequestID = []schemaIndex{
	{
		Table: "request_logs", Name: "idx_request_id",
		SQL: "CREATE INDEX `idx_request_id` ON `request_logs` (`request_id`)",
		Why: "按请求 ID 查日志必须是索引查找，否则日志表全表扫",
	},
}

func init() {
	schemaMigrationTables = append(schemaMigrationTables, schemaMigrationGovernanceTables...)
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsRequestID...)
	schemaMigrationIndexes = append(schemaMigrationIndexes, schemaIndexesRequestID...)
}

// recordSchemaMigration 幂等写入当前版本（currentSchemaVersion）的迁移留痕；
// sig 由 RunMigrations 传入（同一份 migrationMark 指纹，不重复计算口径）；DB 不可用时只告警。
func (a *App) recordSchemaMigration(name, sig string) {
	if a == nil || a.DB == nil {
		return
	}
	if _, _, err := a.DB.Exec(
		"INSERT INTO `schema_migrations` (`version`, `name`, `checksum`, `applied_at`) "+
			"VALUES (?, ?, ?, NOW()) ON DUPLICATE KEY UPDATE `name` = VALUES(`name`), `checksum` = VALUES(`checksum`), `applied_at` = NOW()",
		currentSchemaVersion, name, sig); err != nil {
		log.Printf("migrate: 写入 schema_migrations 失败（下次启动重试）: %v", err)
	}
}

// SchemaMigrationVersion 读取已记录的最新迁移版本；表不存在或查询失败返回 0
func (a *App) SchemaMigrationVersion() int64 {
	if a == nil || a.DB == nil {
		return 0
	}
	row, err := a.DB.QueryRow("SELECT MAX(`version`) AS v FROM `schema_migrations`")
	if err != nil || row == nil {
		return 0
	}
	return int64(intOf(row, "v"))
}

// ConfigVersionRecord 写入一条配置版本（同一 scope 版本号递增），返回新版本号；DB 不可用返回错误
func ConfigVersionRecord(a *App, scopeType, scopeID, valueJSON, changedBy string) (int, error) {
	if scopeType == "" {
		return 0, errors.New("config version: scope_type 不能为空")
	}
	if len(scopeType) > 32 || len(scopeID) > 64 {
		return 0, fmt.Errorf("config version: scope 超长（type=%d id=%d）", len(scopeType), len(scopeID))
	}
	if a == nil || a.DB == nil {
		return 0, errors.New("config version: 数据库未连接")
	}
	_, lastID, err := a.DB.Exec(
		"INSERT INTO `config_versions` (`scope_type`, `scope_id`, `version`, `value_json`, `changed_by`, `changed_at`, `effective_at`) "+
			"SELECT ?, ?, COALESCE(MAX(`version`), 0) + 1, ?, ?, NOW(), NOW() "+
			"FROM `config_versions` WHERE `scope_type` = ? AND `scope_id` = ?",
		scopeType, scopeID, valueJSON, changedBy, scopeType, scopeID)
	if err != nil {
		return 0, err
	}
	row, err := a.DB.QueryRow("SELECT `version` FROM `config_versions` WHERE `id` = ?", lastID)
	if err != nil || row == nil {
		return 0, errors.New("config version: 写入后读回版本号失败")
	}
	return intOf(row, "version"), nil
}

// ConfigVersionLatest 读取某 scope 的最新版本号；无记录或 DB 不可用返回 0
func ConfigVersionLatest(a *App, scopeType, scopeID string) int {
	if a == nil || a.DB == nil {
		return 0
	}
	row, err := a.DB.QueryRow(
		"SELECT MAX(`version`) AS v FROM `config_versions` WHERE `scope_type` = ? AND `scope_id` = ?",
		scopeType, scopeID)
	if err != nil || row == nil {
		return 0
	}
	return intOf(row, "v")
}
