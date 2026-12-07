// 计费修复需要的两张新表（2026-12-07，审查 #3 / #6）。
//
// ## billing_fail_records —— 额度扣减失败的补偿记录
//
// 审查 #3：额度池扣减事务失败时只打一行日志，既不扣包也不转余额，
// 一次数据库抖动就免单一次。重试（billing_consume_fail.go）能救回大半，
// 仍失败的那一小撮必须落成可检索、可回查、可重放的记录——不能只活在
// 日志里（日志没有 request_log_id，也没有金额，人工追不回来）。
//
// 为什么单独建表而不是塞进 balance_logs：balance_logs 是**余额流水**，
// 每一行都对应一次真实的余额变动；扣减失败恰恰是「钱没动」，写进去会让
// 对账把没收到的钱当成收到过。而且 balance_logs 会按保留期清理（7~15 天），
// 补偿记录需要长期留着直到人工处理完。
//
// ## free_daily_claims —— 免费日额度的发放占位（唯一键=幂等闸门）
//
// 审查 #6：free daily 的注释写着「靠 (user_id, 当天日期, 固定 remark)
// 唯一性判断」，而表上根本没有这个唯一键——判据实际是缓存快照，两个实例
// 各跑一次调度就能给同一用户发两份 1000 万 token。
//
// 为什么不按审查建议直接给 user_extra_grant_batches 加
// UNIQUE(user_id, remark)：那个表的 remark 默认是空串，存量用户普遍持有
// 多份「无备注」批次，加唯一键会让迁移直接失败（1062），并且从此管理员
// 给同一用户发第二份无备注的包都会报错。可空列 + 唯一键（NULL 之间不冲突）
// 才是 MySQL 里表达「可选幂等键」的正确写法，而那需要改 usergrant 的写入口。
//
// 这里改用一张**只服务发放动作**的占位表：(user_id, day) 做主键，INSERT
// 成功即「今天这份归我发」，1062 即「今天已发」。它与额度包本身解耦——
// 管理员手工收回当天的包不会破坏幂等，也不会因为 remark 为空而互相冲突。
package app

// schemaMigrationMoneyFixTables 计费修复新增的两张表
//
// 由 init 追加到 schemaMigrationTables（与 migrate_announcement.go 同一范式），
// 建表语句 IF NOT EXISTS，可重复执行。
var schemaMigrationMoneyFixTables = []string{
	`CREATE TABLE IF NOT EXISTS ` + "`billing_fail_records`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`user_id`" + ` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'users.id',
  ` + "`client_key_id`" + ` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'client_keys.id（0=未知）',
  ` + "`source_id`" + ` int(11) NOT NULL DEFAULT '0' COMMENT 'api_sources.id（本次实际源）',
  ` + "`request_log_id`" + ` bigint(20) unsigned DEFAULT NULL COMMENT 'request_logs.id（回查原始请求用）',
  ` + "`model`" + ` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '模型名',
  ` + "`path`" + ` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT 'single=合计池、parts=分项',
  ` + "`tier`" + ` int(11) NOT NULL DEFAULT '-1' COMMENT '本次档位（-1=不限档位）',
  ` + "`attempts`" + ` int(11) NOT NULL DEFAULT '0' COMMENT '已尝试次数（含首次）',
  ` + "`need_tokens`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '应扣的额度量（量纲随 path 不同）',
  ` + "`charge_yuan`" + ` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '这次调用对应的应收金额',
  ` + "`fallback`" + ` varchar(16) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT 'balance=已回落余额通道、none=无通道可用',
  ` + "`state`" + ` tinyint(4) NOT NULL DEFAULT '0' COMMENT '0=待处理、1=已补偿、2=忽略',
  ` + "`reason`" + ` varchar(255) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '最后一次失败原因',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  KEY ` + "`idx_state_created`" + ` (` + "`state`" + `,` + "`created_at`" + `),
  KEY ` + "`idx_user_created`" + ` (` + "`user_id`" + `,` + "`created_at`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='额度扣减失败补偿记录(待人工/脚本重放)'`,

	`CREATE TABLE IF NOT EXISTS ` + "`free_daily_claims`" + ` (
  ` + "`user_id`" + ` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'users.id',
  ` + "`day`" + ` char(10) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '发放日 YYYY-MM-DD（站内时区）',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`user_id`" + `,` + "`day`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='免费日额度发放占位(唯一键即幂等闸门)'`,
}

func init() {
	schemaMigrationTables = append(schemaMigrationTables, schemaMigrationMoneyFixTables...)
}
