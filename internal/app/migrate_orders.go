// 支付订单表建表语句（pay_orders）。
//
// 本文件由 migrate_part3.go 的迁移入口按同一范式合并执行（与其他
// schemaMigration*Tables 一起遍历，IF NOT EXISTS 幂等）。
//
// 为什么订单表要自己存一份而完全不依赖平台：
//
//	平台的 /pay/query 是「对账手段」而不是「账本」。钱是否到账、到账多少、
//	有没有入过余额，必须由我们自己这张表回答——否则平台接口抖动、订单
//	超过平台保留期、甚至换支付服务商时，用户充过的钱就无从证明。
//
// 为什么 out_trade_no 是唯一索引（而不是主键自增 id 兜底）：
//
//	回调是**外部异步事件**，同一笔支付平台可能推多次（文档写明重试 7 次）。
//	「这笔钱已经入过账」的唯一判据只能是「这个单号是否已经变成 PAID」，
//	而让这条判据成立的机制是数据库唯一索引 + 带状态条件的 UPDATE，
//	不是应用层的 if 判断（并发下必失效）。
package app

// schemaMigrationPayTables 支付相关建表语句
var schemaMigrationPayTables = []string{
	`CREATE TABLE IF NOT EXISTS ` + "`pay_orders`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`out_trade_no`" + ` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '我方订单号(幂等键，唯一)',
  ` + "`order_no`" + ` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '支付平台单号(下单成功后回填)',
  ` + "`user_id`" + ` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'users.id：入账对象',
  ` + "`amount`" + ` int(11) NOT NULL DEFAULT '0' COMMENT '金额(分)，与平台交互全程用整数分',
  ` + "`subject`" + ` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '订单标题',
  ` + "`product_id`" + ` varchar(64) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '买了什么(预留：后续额度包等虚拟商品)',
  ` + "`status`" + ` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'CREATED' COMMENT 'CREATED/PAYING/PAID/CLOSED/REFUNDED/FAILED；只有 PAID 代表钱到账',
  ` + "`pay_url`" + ` varchar(2048) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '平台支付内容串(支付宝完整收银台URL可超1100字符，500存不下；不保证可跳转)',
  ` + "`expire_at`" + ` datetime DEFAULT NULL COMMENT '平台给的过期时间，超时后不可再支付',
  ` + "`paid_at`" + ` datetime DEFAULT NULL COMMENT '入账时间(以我方标记 PAID 的时刻为准)',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  ` + "`updated_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_out_trade_no`" + ` (` + "`out_trade_no`" + `),
  KEY ` + "`idx_user`" + ` (` + "`user_id`" + `),
  KEY ` + "`idx_status`" + ` (` + "`status`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='在线支付订单(幂等键=out_trade_no)'`,
}
