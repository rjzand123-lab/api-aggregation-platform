// 页面内容块建表（content_blocks，2026-12-06）。
//
// 与 migrate_announcement.go 同一范式：init 追加到 schemaMigrationTables，
// IF NOT EXISTS 幂等，只增不改，不可能破坏既有数据。
package app

// schemaMigrationContentTables 内容块建表语句
var schemaMigrationContentTables = []string{
	`CREATE TABLE IF NOT EXISTS ` + "`content_blocks`" + ` (
  ` + "`id`" + ` int(10) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`ckey`" + ` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '内容键，如 home_faq / page:user/terms',
  ` + "`title`" + ` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '标题（后台列表显示）',
  ` + "`body`" + ` mediumtext COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '正文',
  ` + "`format`" + ` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'html' COMMENT 'html/text：决定前台怎么渲染',
  ` + "`enabled`" + ` tinyint(4) NOT NULL DEFAULT '1' COMMENT '0=下架(回退到文件版本)',
  ` + "`version`" + ` int(10) unsigned NOT NULL DEFAULT '1' COMMENT '每次保存自增，前端可据此判脏',
  ` + "`updated_by`" + ` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '最后修改的管理员',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  ` + "`updated_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_ckey`" + ` (` + "`ckey`" + `),
  KEY ` + "`idx_enabled`" + ` (` + "`enabled`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='页面内容块')`,
}

func init() {
	schemaMigrationTables = append(schemaMigrationTables, schemaMigrationContentTables...)
}
