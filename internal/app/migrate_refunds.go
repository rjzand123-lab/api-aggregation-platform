// 退款单表（pay_refunds）与「额度批次 ↔ 订单」关联列的迁移（2026-12-07）。
//
// ## 为什么退款单必须独立成表
//
// 审查结论（docs/code-review-20261207/05_安全_支付计费链路.md 第 8 条）：
// 全仓没有任何代码把订单写成 REFUNDED，也没有退款单据表，而后台「已退款金额」
// 与用户端状态文案都在读 REFUNDED —— 报表恒 0 在撒谎。
//
// 产品侧的退款政策当时未定，所以本表**不实现任何自动退款**，只做
// 「人工审核 + 全程留痕」的骨架：任何政策（可退 / 不可退 / 按未消耗折算）
// 都只需要在审核环节改一次判断，不用动表结构、不用删代码。
//
// ## 为什么幂等键是「订单号 + 第几次申请」而不是 uuid
//
// 同一订单可能被拒绝后再次申请（政策允许申诉），所以「一订单一退款单」
// 的唯一约束不能直接建在 out_trade_no 上。这里把幂等键定成
// refund:<out_trade_no>#<该订单已有申请数>：
//
//	第一次申请  → refund:YQ...2001#0
//	被拒绝后再申请 → refund:YQ...2001#1
//	并发两次申请 → 两次都算出同一个键 → 唯一索引 uk_idem 只放行一个
//
// 于是「同一订单并发申请」与「同一请求重复提交」由**同一个唯一索引**兜住，
// 不需要再额外维护「活跃申请」的偏唯一索引（MySQL 没有部分唯一索引）。
//
// ## 为什么 order_no 列加在 user_extra_grant_batches 上
//
// 退款金额按「该批次已用比例」折算，而批次原本只靠 remark 里的一句
// 「订单 YQ... 购买商品#12」与订单相连 —— 那是给人看的，不是给查询用的。
// 加一列订单号后，退款申请可以精确定位到「这笔钱买到的那一份额度」。
// 历史行由 RefundBackfillBatchOrderNo 按 remark + 商品 id 回填，匹配不到
// 就留 NULL（宁可让人指定，也不猜）。
package app

import "strings"

// schemaMigrationRefundTables 退款单建表语句
//
// 本文件由 migrate_part3.go 的迁移入口合并执行（与其他
// schemaMigration*Tables 一起遍历，IF NOT EXISTS 幂等）。
//
// ## 金额单位
//
// 全部 *_fen 列都是**分**（int），没有 decimal、没有浮点。换算口径只有一个：
// 见 refund_calc.go，先做整数比例运算，最后一次 math.Round 落到分。
var schemaMigrationRefundTables = []string{
	strings.Join([]string{
		"CREATE TABLE IF NOT EXISTS `pay_refunds` (",
		"  `id` bigint(20) unsigned NOT NULL AUTO_INCREMENT,",
		"  `idem_key` varchar(96) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT '幂等键 refund:<订单号>#<第几次申请>；唯一索引兜住并发/重复申请',",
		"  `out_trade_no` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT 'pay_orders.out_trade_no',",
		"  `user_id` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'users.id（申请人，申请时校验订单归属）',",
		"  `batch_id` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'user_extra_grant_batches.id；0=无法自动关联（充值单/未回填），审核必须人工填金额',",
		"  `paid_fen` int(11) NOT NULL DEFAULT '0' COMMENT '订单实付快照(分)，申请时取自 pay_orders.pay_amount/amount',",
		"  `request_fen` int(11) NOT NULL DEFAULT '0' COMMENT '用户申请金额(分)',",
		"  `consumed_fen` int(11) NOT NULL DEFAULT '0' COMMENT '已消耗金额(分)：服务端按该批次已用比例折算，不信前端',",
		"  `refundable_fen` int(11) NOT NULL DEFAULT '0' COMMENT '可退金额(分)=实付-已消耗，封顶申请金额',",
		"  `approved_fen` int(11) NOT NULL DEFAULT '0' COMMENT '审核通过的实际退款金额(分)，报表按它统计',",
		"  `used_ppm` int(10) unsigned NOT NULL DEFAULT '0' COMMENT '已用比例(百万分比)，1000000=用完；留痕用',",
		"  `reason` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '用户申请原因',",
		"  `status` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT 'PENDING' COMMENT 'PENDING待审核/APPROVED已通过/REJECTED已拒绝；只允许从 PENDING 迁出',",
		"  `calc_state` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT 'OK=已按批次比例算出/NO_BATCH=无批次，需人工核定金额',",
		"  `calc_note` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '计算口径说明（给审核人看，不对外）',",
		"  `auditor` varchar(50) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '审核人（管理员名）',",
		"  `audit_remark` varchar(500) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '审核备注：拒绝原因 / 线下退款要求与凭证',",
		"  `reviewed_at` datetime DEFAULT NULL COMMENT '审核时刻',",
		"  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,",
		"  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,",
		"  PRIMARY KEY (`id`),",
		"  UNIQUE KEY `uk_idem` (`idem_key`),",
		"  KEY `idx_order` (`out_trade_no`),",
		"  KEY `idx_user_id_id` (`user_id`,`id`),",
		"  KEY `idx_status_id` (`status`,`id`)",
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='退款申请单(人工审核+全程留痕，不自动调支付渠道)'",
	}, "\n"),
}

// schemaMigrationsRefund 额度批次与订单的关联列
//
// 可空：历史批次没有订单号，回填匹配不到就保持 NULL，
// 退款申请时由审核人人工指定金额（见 refund_apply.go 的 NO_BATCH 分支）。
var schemaMigrationsRefund = []schemaColumn{
	{
		Table: "user_extra_grant_batches", Column: "order_no",
		DDL: "varchar(64) COLLATE utf8mb4_unicode_ci DEFAULT NULL COMMENT '该批次对应的 pay_orders.out_trade_no；NULL=历史数据未关联'",
		Why: "退款要按订单号找到这笔钱买到的那一份额度，才能按已用比例折算可退金额",
	},
}

// init 把本批迁移并入全局清单（与 migrate_grantkind.go 同一范式）
//
// 索引单独 append 而不是写进 migrate_part2.go 的 schemaMigrationIndexes 字面量：
// 谁定义表谁负责它的索引，合并点跟着定义走（教训见 adminapi_handlers.go 的说明）。
// 包级变量先于所有 init 完成初始化，因此这里 append 一定安全。
func init() {
	schemaMigrationsCore = append(schemaMigrationsCore, schemaMigrationsRefund...)
	schemaMigrationIndexes = append(schemaMigrationIndexes, schemaIndex{
		Table: "user_extra_grant_batches", Name: "idx_order_no",
		SQL: "CREATE INDEX `idx_order_no` ON `user_extra_grant_batches` (`order_no`)",
		Why: "退款申请按订单号反查额度批次，缺索引时每次申请全表扫",
	})
}
