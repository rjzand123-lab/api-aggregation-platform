// 资金审计账本（balance_audit_logs，2026-11-27 新增）
//
// 为什么要独立于 balance_logs：
//
//	balance_logs 是「逐笔流水」，模型调用每打一次上游就写一行——一个活跃用户
//	一天几百上千行，且该表按 balance_log_retain_days（默认 7~15 天）自动清理。
//	排查「这笔钱是哪来的/怎么没的」时，几百条 consume 把几条关键入账彻底淹没，
//	而且超过保留期后连证据都没了。
//
//	本表只记**资金事件**：入账、扣减、额度互转。模型调用消费**不逐笔记录**，
//	因此行数少、可长期保存、永不自动清理。这是「查账本」而非「查明细」。
//
// 与 balance_logs 的分工：
//
//	balance_logs    逐笔流水（含消费明细、token、模型），短期保留，用于对账与展示
//	balance_audit   资金事件 + 变动前后完整余额构成，长期保留，用于排查与审计
//
// 关键设计：每条记录都存「变动前 / 变动后」的**三项**余额（总额/赠送/充值）。
// 只存变动额是不够的——同一个「+10」，可能是纯充值、可能是纯赠送、
// 也可能是赠送带有效期；而排查时最需要知道的恰恰是「这笔之后，他的钱
// 里有多少是会过期的」。三项快照让任何一条记录都能独立回答这个问题。
package app

// 审计事件类型（balance_audit_logs.type）
const (
	AuditTypeCheckin  = "checkin"      // 每日签到赠送
	AuditTypeRedeem   = "redeem"       // 卡密兑换
	AuditTypeAdjust   = "adjust"       // 管理员调整（充值/赠送/扣减统一归此，方向看 amount）
	AuditTypeConvert  = "convert"      // 额度互转（赠送↔充值，总额不变）
	AuditTypeGrantExp = "grant_expire" // 赠送批次到期清零（被动事件，也值得留痕）
	// AuditTypeRecharge 在线支付到账（2026-12-03 新增）
	//
	// 为什么不并入 adjust：adjust 的语义是「管理员手工改的」，排查资金异常时
	// 第一件事就是看「有多少是人工动的」。支付到账是用户自己付的钱，
	// 混进 adjust 会让这个筛选彻底失去意义。
	AuditTypeRecharge = "recharge"

	// AuditTypeGrant 平台赠送（2026-12-16 新增）
	//
	// 目前只有「充值加送」在用：它是充值带来的、但不是用户付的钱，
	// 记成 recharge 会和订单实付金额对不上账。与 adjust 也不同——
	// adjust 是管理员手工改的，这里是系统按配置自动送的。
	AuditTypeGrant = "grant"

	// AuditTypeRefundApply 用户申请退款（2026-12-07 新增）
	//
	// amount 恒为 0：申请本身不动钱。记进来的理由是「有金额后果的事件起点」——
	// 事后查「这笔单什么时候开始有争议、当时算出的可退是多少」时，
	// 业务表里同一订单可能已有多条申请，账本上这一条是独立且不可改的。
	AuditTypeRefundApply = "refund_apply"

	// AuditTypeRefund 退款审核通过（2026-12-07 新增）
	//
	// amount 记负数（钱流出平台）。**不自动调支付渠道退款**，这条记录的含义是
	// 「我方账务上承认这笔钱要退」，实际打款由人拿订单号去渠道后台操作，
	// 凭证写在同一事件的 remark 里。
	AuditTypeRefund = "refund"
)

// schemaMigrationAuditTables 资金审计表建表语句
//
// 索引说明：
//
//	idx_user_id_id   —— 按用户倒序翻页（管理端「该用户资金事件」主查询）
//	idx_user_type    —— 按用户 + 类型筛选（「他所有卡密兑换」这类排查）
//	idx_created      —— 全站按时间倒序（「今天有哪些资金事件」）
//
// 刻意**不建**任何清理任务：本表就是为「永不自动清理」而存在的。
var schemaMigrationAuditTables = []string{
	`CREATE TABLE IF NOT EXISTS ` + "`balance_audit_logs`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`user_id`" + ` int(10) unsigned NOT NULL COMMENT 'users.id',
  ` + "`type`" + ` varchar(24) COLLATE utf8mb4_unicode_ci NOT NULL COMMENT 'checkin签到 redeem卡密 adjust调整 convert互转 grant_expire赠送到期 recharge在线支付 refund_apply申请退款 refund退款通过',

  ` + "`amount`" + ` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '本次总余额变动额(入账正/扣减负；convert为0)',

  ` + "`balance_before`" + ` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '变动前 总余额',
  ` + "`granted_before`" + ` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '变动前 其中赠送',
  ` + "`topup_before`" + ` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '变动前 其中充值',

  ` + "`balance_after`" + ` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '变动后 总余额',
  ` + "`granted_after`" + ` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '变动后 其中赠送',
  ` + "`topup_after`" + ` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '变动后 其中充值',

  ` + "`expire_at`" + ` datetime DEFAULT NULL COMMENT '本次入账赠送的到期时间(NULL=无赠送/永不过期)',

  ` + "`remark`" + ` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '事件说明',
  ` + "`operator`" + ` varchar(50) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '操作者：管理员名/system/redeem',
  ` + "`ref_type`" + ` varchar(24) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '关联对象类型：redeem_code/adjust/checkin',
  ` + "`ref_id`" + ` varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '关联对象标识(如卡密号)，排查时可直接搜',
  ` + "`balance_log_id`" + ` bigint(20) unsigned DEFAULT NULL COMMENT '对应的 balance_logs.id(该表被清理后仍可定位)',

  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  KEY ` + "`idx_user_id_id`" + ` (` + "`user_id`" + `,` + "`id`" + `),
  KEY ` + "`idx_user_type`" + ` (` + "`user_id`" + `,` + "`type`" + `),
  KEY ` + "`idx_created`" + ` (` + "`created_at`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='资金审计账本(只记资金事件，永不自动清理)'`,
}
