// used_nonces 表迁移（阶段 7 T7.14）：GET 签名 nonce 去重存储。
//
// 与 migrate_risk.go 分开：那边由风控任务维护，本文件只负责本任务的表，
// 避免并行改动同一迁移文件产生合并冲突。迁移清单统一由 init 追加。
package app

// schemaMigrationUsedNonceTables GET 签名 nonce 去重表
var schemaMigrationUsedNonceTables = []string{
	"CREATE TABLE IF NOT EXISTS `used_nonces` (" +
		"  `nonce` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT 'sha256(scope|nonce) 前 128 位 hex'," +
		"  `expires_at` datetime NOT NULL COMMENT '过期时刻（超出时间窗即可清理）'," +
		"  PRIMARY KEY (`nonce`)," +
		"  KEY `idx_expires` (`expires_at`)" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='签名 nonce 去重（插入冲突即拒绝，过期可清理）'",
}

func init() {
	schemaMigrationTables = append(schemaMigrationTables, schemaMigrationUsedNonceTables...)
}
