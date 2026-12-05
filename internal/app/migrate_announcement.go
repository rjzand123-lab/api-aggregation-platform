// 站内公告表（announcements，2026-12-06）。
//
// ## 为什么需要它
//
// 在此之前项目没有任何「通知用户」的通道。定价变更、服务中断、
// 功能上线都只能靠用户自己发现，或者逐个发消息。公告是基础设施，
// 不是某个功能的一部分。
//
// ## 为什么 require_ack 与 level 分开
//
// 两者回答不同问题：
//   level       这条公告多重要（决定视觉样式与排序）
//   require_ack 用户必须点「我知道了」才不再出现
//
// 一条 important 公告可以只是醒目提示（不强制确认）；一条 info 公告
// 也可能必须确认（如「服务条款已更新」）。合并成一个字段就无法表达。
//
// ## 为什么 start_at / end_at 允许 NULL
//
// NULL 表示「立即生效 / 永不结束」，这是绝大多数公告的用法。
// 若强制填时间，管理员每次发公告都要编一个结束时间，反而更容易填错。
package app

// schemaMigrationAnnouncementTables 公告建表语句
//
// 由 init 追加到 schemaMigrationTables（与 migrate_orders.go 同一范式），
// IF NOT EXISTS 幂等。
var schemaMigrationAnnouncementTables = []string{
	`CREATE TABLE IF NOT EXISTS ` + "`announcements`" + ` (
  ` + "`id`" + ` int(10) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`title`" + ` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '标题',
  ` + "`content`" + ` text COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '正文(纯文本，换行保留)',
  ` + "`level`" + ` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'info' COMMENT 'info/warn/important：决定样式与排序',
  ` + "`enabled`" + ` tinyint(4) NOT NULL DEFAULT '1' COMMENT '0=下架(不再展示)',
  ` + "`require_ack`" + ` tinyint(4) NOT NULL DEFAULT '0' COMMENT '1=必须点「我知道了」才不再弹',
  ` + "`start_at`" + ` datetime DEFAULT NULL COMMENT '生效开始，NULL=立即',
  ` + "`end_at`" + ` datetime DEFAULT NULL COMMENT '生效结束，NULL=永久',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  ` + "`updated_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  KEY ` + "`idx_enabled`" + ` (` + "`enabled`" + `),
  KEY ` + "`idx_window`" + ` (` + "`start_at`" + `, ` + "`end_at`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='站内公告'`,
}

func init() {
	schemaMigrationTables = append(schemaMigrationTables, schemaMigrationAnnouncementTables...)
}
