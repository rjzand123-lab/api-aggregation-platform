// 阶段 6 TokenPlan 域建表迁移（6 张表）。范式同 migrate_p4_tables.go：DDL 放包级切片，init() 追加到 schemaMigrationTables
// （RunMigrations 统一执行），IF NOT EXISTS 幂等；本文件不修改 migrate.go。resource_pools 资源池（basic/intermediate/advanced/top）
// / token_plans 套餐产品（额度与售价分离）/ token_plan_purchases 购买实例（幂等键唯一）/ token_plan_consumptions 逐笔消费
// （request_id 唯一）/ token_plan_reservations 预扣单 / token_plan_refunds 退款单（规则化退款 + 审批开关）。
// 金额一律 bigint（µ 元）；主键 bigint unsigned AUTO_INCREMENT。详见 ADR 0006 §8、§12。
package app

// schemaMigrationTokenPlanTables 阶段 6 TokenPlan 域 6 张表
var schemaMigrationTokenPlanTables = []string{
	`CREATE TABLE IF NOT EXISTS ` + "`resource_pools`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`code`" + ` varchar(16) NOT NULL COMMENT 'basic|intermediate|advanced|top',
  ` + "`name`" + ` varchar(32) NOT NULL DEFAULT '',
  ` + "`level`" + ` int(11) NOT NULL DEFAULT '0' COMMENT '0=basic 1=intermediate 2=advanced 3=top',
  ` + "`status`" + ` tinyint(4) NOT NULL DEFAULT '1' COMMENT '1=启用 0=停用',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_code`" + ` (` + "`code`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='资源池（TokenPlan 四级资源池）'`,

	`CREATE TABLE IF NOT EXISTS ` + "`token_plans`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`name`" + ` varchar(128) NOT NULL COMMENT '套餐名',
  ` + "`pool_id`" + ` bigint(20) unsigned NOT NULL COMMENT 'resource_pools.id（决定可用的资源池）',
  ` + "`pool_code`" + ` varchar(16) NOT NULL DEFAULT '' COMMENT '资源池 code 冗余，匹配直接用',
  ` + "`price_version_id`" + ` bigint(20) unsigned NOT NULL DEFAULT '0' COMMENT '价格版本（售价与额度分离，额度标定引用）',
  ` + "`plan_version`" + ` int(11) NOT NULL DEFAULT '1' COMMENT '套餐版本',
  ` + "`quota_tokens`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '额度 token 总数（PlanTokens 口径）',
  ` + "`token_unit_divisor`" + ` int(11) NOT NULL DEFAULT '1' COMMENT '缓存命中计入额度除数（默认 1，口径同 tokenPlanCacheDivisor）',
  ` + "`valid_days`" + ` int(11) NOT NULL DEFAULT '0' COMMENT '有效期天数，0=永久',
  ` + "`purchase_tier_min`" + ` int(11) NOT NULL DEFAULT '0' COMMENT '最低购买者档位（0=不限）',
  ` + "`status`" + ` tinyint(4) NOT NULL DEFAULT '1' COMMENT '1=上架 0=下架',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_name_version`" + ` (` + "`name`" + `,` + "`plan_version`" + `),
  KEY ` + "`idx_pool`" + ` (` + "`pool_id`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='TokenPlan 套餐产品（额度与售价分离）'`,

	`CREATE TABLE IF NOT EXISTS ` + "`token_plan_purchases`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`user_id`" + ` bigint(20) unsigned NOT NULL COMMENT 'users.id',
  ` + "`plan_id`" + ` bigint(20) unsigned NOT NULL COMMENT 'token_plans.id',
  ` + "`plan_version`" + ` int(11) NOT NULL DEFAULT '1' COMMENT '购买时套餐版本',
  ` + "`pool_code`" + ` varchar(16) NOT NULL DEFAULT '' COMMENT '购买时资源池 code（不自动跨级）',
  ` + "`quota_tokens_total`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '总额度 token',
  ` + "`quota_tokens_used`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '已用 token',
  ` + "`quota_tokens_reserved`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '在途预扣 token',
  ` + "`status`" + ` varchar(16) NOT NULL DEFAULT 'active' COMMENT 'active|exhausted|expired|refunded',
  ` + "`purchased_at`" + ` datetime DEFAULT NULL COMMENT '购买时间',
  ` + "`expires_at`" + ` datetime DEFAULT NULL COMMENT '到期时间（NULL=永不过期）',
  ` + "`price_paid_u`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '实付金额 µ 元',
  ` + "`idempotency_key`" + ` varchar(128) NOT NULL DEFAULT '' COMMENT '幂等键（支付订单号/唯一）',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_idempotency_key`" + ` (` + "`idempotency_key`" + `),
  KEY ` + "`idx_user_pool_status`" + ` (` + "`user_id`" + `,` + "`pool_code`" + `,` + "`status`" + `),
  KEY ` + "`idx_expires_at`" + ` (` + "`expires_at`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='TokenPlan 购买实例'`,

	`CREATE TABLE IF NOT EXISTS ` + "`token_plan_consumptions`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`purchase_id`" + ` bigint(20) unsigned NOT NULL COMMENT 'token_plan_purchases.id',
  ` + "`request_id`" + ` varchar(64) NOT NULL DEFAULT '' COMMENT '请求唯一 id',
  ` + "`request_log_id`" + ` bigint(20) unsigned NOT NULL DEFAULT '0',
  ` + "`model`" + ` varchar(191) NOT NULL DEFAULT '',
  ` + "`source_id`" + ` bigint(20) unsigned NOT NULL DEFAULT '0',
  ` + "`pool_id`" + ` bigint(20) unsigned NOT NULL DEFAULT '0',
  ` + "`hit_tokens`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '缓存命中输入（原始量）',
  ` + "`miss_tokens`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '未命中输入（原始量）',
  ` + "`out_tokens`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '输出（原始量）',
  ` + "`billed_tokens`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '计费 token（PlanTokens 口径）',
  ` + "`price_snapshot_id`" + ` bigint(20) unsigned NOT NULL DEFAULT '0' COMMENT '价格快照 id',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_request_id`" + ` (` + "`request_id`" + `),
  KEY ` + "`idx_purchase_created`" + ` (` + "`purchase_id`" + `,` + "`created_at`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='TokenPlan 逐笔消费明细（长期账本，不清理）'`,

	`CREATE TABLE IF NOT EXISTS ` + "`token_plan_reservations`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`request_id`" + ` varchar(64) NOT NULL DEFAULT '' COMMENT '请求唯一 id',
  ` + "`purchase_id`" + ` bigint(20) unsigned NOT NULL COMMENT 'token_plan_purchases.id',
  ` + "`reserved_tokens`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '预扣 token',
  ` + "`status`" + ` varchar(16) NOT NULL DEFAULT 'active' COMMENT 'active|settled|released|expired',
  ` + "`expires_at`" + ` datetime DEFAULT NULL COMMENT '预扣过期时间（NULL=不设）',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_request_id`" + ` (` + "`request_id`" + `),
  KEY ` + "`idx_purchase_status`" + ` (` + "`purchase_id`" + `,` + "`status`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='TokenPlan 额度预扣单'`,

	`CREATE TABLE IF NOT EXISTS ` + "`token_plan_refunds`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`purchase_id`" + ` bigint(20) unsigned NOT NULL COMMENT 'token_plan_purchases.id',
  ` + "`amount_u`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '退款金额 µ 元',
  ` + "`reason`" + ` varchar(255) NOT NULL DEFAULT '',
  ` + "`operator`" + ` varchar(64) NOT NULL DEFAULT '' COMMENT '操作人（auto=规则自动）',
  ` + "`status`" + ` varchar(16) NOT NULL DEFAULT 'pending' COMMENT 'auto|pending|approved|rejected|executed',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  KEY ` + "`idx_purchase`" + ` (` + "`purchase_id`" + `),
  KEY ` + "`idx_status`" + ` (` + "`status`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='TokenPlan 退款单'`,
}

// init 把 TokenPlan 建表清单挂到 schemaMigrationTables（RunMigrations 会执行）
func init() {
	schemaMigrationTables = append(schemaMigrationTables, schemaMigrationTokenPlanTables...)
}

// SeedResourcePools 幂等写入四级资源池种子数据（basic/intermediate/advanced/top）
//
// 由迁移流程或启动时调用。INSERT IGNORE 依赖唯一键 uk_code，重复执行无副作用。
// 返回错误时交由调用方决定告警还是失败。
func (a *App) SeedResourcePools() error {
	if a == nil || a.DB == nil {
		return nil
	}
	seed := []struct {
		code, name string
		level      int
	}{
		{"basic", "初级", 0},
		{"intermediate", "中级", 1},
		{"advanced", "高级", 2},
		{"top", "顶级", 3},
	}
	for _, s := range seed {
		if _, _, err := a.DB.Exec(
			"INSERT IGNORE INTO `resource_pools` (`code`, `name`, `level`, `status`) VALUES (?, ?, ?, 1)",
			s.code, s.name, s.level); err != nil {
			return err
		}
	}
	return nil
}
