// 邀请机制的增量迁移：邀请码列、邀请返利表、邀请赠包幂等表。
//
// 三张结构各自回答一个问题：
//
//	users.inviter_id / invite_code  谁邀请的、我的邀请码是什么
//	invite_rebates                  每一笔返利（含被撤销的），唯一索引兜住重复入账
//	invite_grants                   注册赠包只发一次的凭证，唯一索引兜住并发/重试
//
// 返利金额用 decimal(12,6) 与 users.balance 同精度，不用分：返利口径是
// 「实付金额 × 百分比」，按分取整会在小额订单上把 5% 抹成 0。
package app

import "strings"

// schemaMigrationInviteTables 邀请相关建表语句
var schemaMigrationInviteTables = []string{
	strings.Join([]string{
		"CREATE TABLE IF NOT EXISTS `invite_rebates` (",
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,",
		"  `inviter_id` int(10) unsigned NOT NULL COMMENT '获得返利的邀请人 users.id',",
		"  `invitee_id` int(10) unsigned NOT NULL COMMENT '产生消费的被邀请人 users.id',",
		"  `order_id` bigint(20) unsigned NOT NULL DEFAULT '0' COMMENT 'pay_orders.id；唯一索引兜住同一订单重复返利',",
		"  `out_trade_no` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '订单号快照，对账用',",
		"  `order_amount` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '订单实付金额(元)，返利基数',",
		"  `rate_percent` int(11) NOT NULL DEFAULT '5' COMMENT '返利比例(整数百分比)，发放时快照，后续改配置不影响历史',",
		"  `amount` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '实际返利金额(元)',",
		"  `status` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'granted' COMMENT 'granted已发放/revoked已撤销（退款扣回）',",
		"  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,",
		"  `revoked_at` datetime DEFAULT NULL COMMENT '撤销时刻（退款扣回）',",
		"  PRIMARY KEY (`id`),",
		"  UNIQUE KEY `uk_order` (`order_id`),",
		"  KEY `idx_inviter_invitee` (`inviter_id`,`invitee_id`),",
		"  KEY `idx_invitee` (`invitee_id`)",
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='邀请返利流水'",
	}, "\n"),
	strings.Join([]string{
		"CREATE TABLE IF NOT EXISTS `invite_grants` (",
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,",
		"  `inviter_id` int(10) unsigned NOT NULL COMMENT '获赠额度包的邀请人 users.id',",
		"  `invitee_id` int(10) unsigned NOT NULL COMMENT '触发赠送的被邀请人 users.id',",
		"  `batch_id` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'user_extra_grant_batches.id，便于追溯/回收',",
		"  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,",
		"  PRIMARY KEY (`id`),",
		"  UNIQUE KEY `uk_invitee` (`invitee_id`)",
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='邀请注册赠包发放记录'",
	}, "\n"),
}

// schemaMigrationsInvite 邀请机制的列清单
var schemaMigrationsInvite = []schemaColumn{
	{
		Table: "users", Column: "inviter_id",
		DDL: "int(10) unsigned DEFAULT NULL COMMENT '邀请人 users.id；NULL=自然注册（无邀请）'",
		Why: "注册时记录是谁邀请的；缺列则返利与赠包都找不到邀请人",
	},
	{
		Table: "users", Column: "invite_code",
		DDL: "varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '本人的邀请码（随机，用于生成邀请链接）'",
		Why: "邀请链接靠它识别来源；缺列则无法生成自己的分享链接",
	},
}

// schemaIndexesInvite 邀请机制需要确保的索引
var schemaIndexesInvite = []schemaIndex{
	{
		Table: "users", Name: "idx_inviter",
		SQL: "CREATE INDEX `idx_inviter` ON `users` (`inviter_id`)",
		Why: "按邀请人统计/列出其邀请的人",
	},
	{
		Table: "users", Name: "uk_invite_code",
		SQL: "CREATE UNIQUE INDEX `uk_invite_code` ON `users` (`invite_code`)",
		Why: "邀请码必须唯一，否则链接指向会串人",
		Unique: true,
	},
}

func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsInvite...)
	schemaMigrationIndexes = append(schemaMigrationIndexes, schemaIndexesInvite...)
}
