// 本文件由 migrate.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

// schemaMigrationTables 需要整表新建的迁移（IF NOT EXISTS，无数据破坏风险）
//
// user_grant_batches：赠送额度按批次分别记账。
//
// 为什么需要它：users.granted_expire_at 是**单一**过期时间，而需求要求
// 「按金额加权/分别记账」——同一用户先后用两张不同有效期的赠送卡，
// 旧卡应该按自己的有效期过期，而不是被新卡的日期覆盖或反过来覆盖新卡。
// 只有分批记账才能做到「先到期的先扣（FIFO）」而不误伤后面那批。
var schemaMigrationTables = []string{
	`CREATE TABLE IF NOT EXISTS ` + "`user_grant_batches`" + ` (
  ` + "`id`" + ` bigint(20) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`user_id`" + ` int(10) unsigned NOT NULL,
  ` + "`amount`" + ` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '本批赠送金额',
  ` + "`remain`" + ` decimal(12,6) NOT NULL DEFAULT '0.000000' COMMENT '本批剩余(扣费按FIFO扣减)',
  ` + "`source`" + ` varchar(32) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '来源:redeem/grant/checkin',
  ` + "`remark`" + ` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '',
  ` + "`created_at`" + ` datetime NOT NULL,
  ` + "`expire_at`" + ` datetime DEFAULT NULL COMMENT 'NULL=永不过期',
  PRIMARY KEY (` + "`id`" + `),
  KEY ` + "`idx_user_expire`" + ` (` + "`user_id`" + `,` + "`expire_at`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='赠送额度批次(按金额加权过期)'`,

	// user_extra_grants：给单个用户临时提升可用档位并限定 token 总量（2026-11-24）。
	//
	// 为什么独立成表而不是往 users 加几列：
	//   - 这是「运营活动/补偿」性质的临时授权，不是用户的固有属性，
	//     放 users 会让 users 表语义被污染（level 是固有等级，这里是临时加码）
	//   - 独立表可以整行删除（彻底收回），而 users 加列删除后留下 NULL 语义模糊
	//   - user_id 唯一键保证「一个用户一份额度」，避免出现多行时判定口径歧义
	//
	// 已废弃（2026-11-25）：本表被 user_extra_grant_batches 取代。
	// 保留建表语句只为「老库启动不报错」，运行期不再读写它；
	// 历史数据由 GrantBatchMigrateExtra 一次性搬到新表（幂等）。
	`CREATE TABLE IF NOT EXISTS ` + "`user_extra_grants`" + ` (
  ` + "`id`" + ` int(10) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`user_id`" + ` int(10) unsigned NOT NULL COMMENT 'users.id',
  ` + "`tier_mask`" + ` tinyint(3) unsigned NOT NULL DEFAULT '0' COMMENT '额外开放的档位掩码：免费1 中等2 高级4 付费8',
  ` + "`token_limit`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT 'token总额度，0=不限量',
  ` + "`token_used`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '已用token(原子自增)',
  ` + "`deduct_mode`" + ` tinyint(4) NOT NULL DEFAULT '2' COMMENT '扣费模式：0=不扣余额 1=照常扣费 2=半价扣费',
  ` + "`expire_at`" + ` datetime DEFAULT NULL COMMENT '到期时间，NULL=永不过期',
  ` + "`enabled`" + ` tinyint(4) NOT NULL DEFAULT '1' COMMENT '总开关：0=停用(立即回落) 1=启用',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  ` + "`updated_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  UNIQUE KEY ` + "`uk_user`" + ` (` + "`user_id`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='用户额外额度(临时提档+token封顶)'`,

	// user_extra_grant_batches：额外额度**按批次**分别记账（2026-11-25）。
	//
	// 为什么替代 user_extra_grants（user_id 唯一键）：
	//
	//	需求场景：「送 7 天额度，用了剩 200，又发了一份新的」
	//	→ 旧的那 200 必须在**自己的**到期日作废，新份不受影响。
	//
	// 单行表做不到这件事：只有一个 expire_at，要么把新份的日期套给旧份
	// （旧份延寿 = 多送），要么把旧份日期压给新份（用户吃亏）。两种都错。
	// 只有每份一行、各自存 expire_at，才能「谁到期谁失效」。
	//
	// 与 user_grant_batches（赠送金额）设计同构，但无法复用同一张表：
	// 那个按**金额**记账（decimal 元），这里按 **token 量**记账（bigint 个），
	// 且额度还带档位掩码与扣费模式。
	//
	// 关键约束：
	//   - user_id **不是**唯一键（这就是改造的全部意义，允许一个用户多行）
	//   - 判定「有效」= enabled=1 && 未过期 && token_used < token_limit
	//   - 扣量按 FIFO：先到期的先扣（避免先到期的没扣完就作废 = 白送）
	//   - 档位取并集：所有有效批次的 tier_mask 按位或
	`CREATE TABLE IF NOT EXISTS ` + "`user_extra_grant_batches`" + ` (
  ` + "`id`" + ` int(10) unsigned NOT NULL AUTO_INCREMENT,
  ` + "`user_id`" + ` int(10) unsigned NOT NULL COMMENT 'users.id',
  ` + "`tier_mask`" + ` tinyint(3) unsigned NOT NULL DEFAULT '0' COMMENT '本批开放的档位掩码：免费1 中等2 高级4 付费8 反代16',
  ` + "`token_limit`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '本批token额度，0=不限量',
  ` + "`token_used`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '本批已用token(原子自增)',
  ` + "`deduct_mode`" + ` tinyint(4) NOT NULL DEFAULT '2' COMMENT '扣费模式：0=不扣余额 1=照常扣费 2=半价扣费',
  ` + "`expire_at`" + ` datetime DEFAULT NULL COMMENT '本批到期时间，NULL=永不过期',
  ` + "`enabled`" + ` tinyint(4) NOT NULL DEFAULT '1' COMMENT '总开关：0=停用(立即失效) 1=启用',
  ` + "`remark`" + ` varchar(200) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '备注(便于区分哪批是哪次赠送)',
  ` + "`created_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  ` + "`updated_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`id`" + `),
  KEY ` + "`idx_user`" + ` (` + "`user_id`" + `),
  KEY ` + "`idx_user_expire`" + ` (` + "`user_id`" + `,` + "`expire_at`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='用户额外额度批次(每批独立到期)'`,

	// usage_daily：按「日期 × 用户 × 源」的日汇总（2026-11-24）。
	//
	// 为什么需要它：所有趋势图原先直接聚合 request_logs 明细。一旦
	// 清理日志（logs_purge），近 7 天曲线与今日各源/排行立刻变成空白——
	// 历史统计本不该被「删明细」抹掉。汇总表与明细同源产生、独立留存，
	// 清理明细只影响可追溯的逐条记录，不影响统计。
	//
	// 为什么粒度到「源」而不是只做全站一行：需求要求管理端能看到
	// 「每个用户今天用了多少、成功失败多少」以及「各上游分别多少」。
	// 一行 = 一个用户在某天对某个源的用量，全站数据由这些行求和得到，
	// 既满足分散展示，又避免再存一份冗余的总计行（总计可由 SUM 精确还原）。
	//
	// 体积：单行约 150 字节。1000 用户 × 每天命中 3 个源 × 365 天 ≈ 11 万行/年
	// ≈ 17 MB/年，不到明细表的百分之一，可长期保留。
	`CREATE TABLE IF NOT EXISTS ` + "`usage_daily`" + ` (
  ` + "`day`" + ` date NOT NULL COMMENT '统计日（站点时区）',
  ` + "`user_id`" + ` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'users.id；0=未绑定用户（超级密钥）',
  ` + "`source_id`" + ` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'api_sources.id；0=未命中源(如鉴权失败)',
  ` + "`ok_n`" + ` int(11) NOT NULL DEFAULT '0' COMMENT '成功请求数',
  ` + "`fail_n`" + ` int(11) NOT NULL DEFAULT '0' COMMENT '失败请求数',
  ` + "`prompt_tokens`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '输入token(仅成功请求)',
  ` + "`completion_tokens`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '输出token(仅成功请求)',
  ` + "`cached_tokens`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '缓存命中token(仅成功请求)',
  ` + "`ms_sum`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '成功请求响应耗时合计(毫秒)，用于算平均',
  ` + "`ms_n`" + ` int(11) NOT NULL DEFAULT '0' COMMENT '计入耗时平均的成功请求数(response_ms>0)',
  ` + "`updated_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`day`" + `,` + "`user_id`" + `,` + "`source_id`" + `),
  KEY ` + "`idx_user_day`" + ` (` + "`user_id`" + `,` + "`day`" + `),
  KEY ` + "`idx_source_day`" + ` (` + "`source_id`" + `,` + "`day`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='日用量汇总(日期×用户×源，清空明细不受影响)'`,

	// usage_daily_model：按「日期 × 用户 × 模型」的日汇总（2026-11-24）。
	//
	// 为什么单独一张表：模型 Top 与「某用户用了哪些模型」是两个不同维度的
	// 组合（用户×模型），与 usage_daily 的（用户×源）无法互相推导。
	// 行数同样受「每用户每日实际调用的模型数」限制，量级很小。
	//
	// token 三列（2026-11-24 追加）：管理端趋势图悬停要展示
	// 「某个用户用某个模型产生了多少 token」，只有调用次数 n 做不到。
	// 口径与 usage_daily 完全一致（仅成功请求；cached 是 prompt 的子集）。
	`CREATE TABLE IF NOT EXISTS ` + "`usage_daily_model`" + ` (
  ` + "`day`" + ` date NOT NULL COMMENT '统计日（站点时区）',
  ` + "`user_id`" + ` int(10) unsigned NOT NULL DEFAULT '0' COMMENT 'users.id；0=未绑定用户',
  ` + "`model`" + ` varchar(100) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '请求模型',
  ` + "`n`" + ` int(11) NOT NULL DEFAULT '0' COMMENT '成功请求数',
  ` + "`prompt_tokens`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '输入token合计(仅成功请求)',
  ` + "`completion_tokens`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '输出token合计(仅成功请求)',
  ` + "`cached_tokens`" + ` bigint(20) NOT NULL DEFAULT '0' COMMENT '缓存命中token合计(仅成功请求)',
  ` + "`updated_at`" + ` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (` + "`day`" + `,` + "`user_id`" + `,` + "`model`" + `),
  KEY ` + "`idx_day_n`" + ` (` + "`day`" + `,` + "`n`" + `)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='日模型用量汇总(日期×用户×模型)'`,
}

// schemaMigrationIndexes 需要确保存在的索引（先查 information_schema 再建）
var schemaMigrationIndexes = []schemaIndex{
	{
		Table: "user_grant_batches", Name: "idx_user_expire",
		SQL: "CREATE INDEX `idx_user_expire` ON `user_grant_batches` (`user_id`, `expire_at`)",
		Why: "按用户取批次时走索引",
	},
	{
		// 2026-11-25：钱包页消费统计的复合索引。
		//
		// 钱包每次打开要按 (user_id, type) 过滤再按 (source_id, model) 分组，
		// 而原索引只有 (user_id, created_at) 与单独的 type——MySQL 只能挑
		// 其中一个，另一个回表过滤。加上 (user_id, type, created_at) 后
		// 过滤条件全部走索引，且 created_at 在末尾仍可服务时间范围条件。
		Table: "balance_logs", Name: "idx_user_type_created",
		SQL: "CREATE INDEX `idx_user_type_created` ON `balance_logs` (`user_id`, `type`, `created_at`)",
		Why: "钱包消费统计按用户+类型过滤并聚合，缺该索引会回表扫全部流水",
	},
}

// schemaColumnFixes 修正既有列的属性（幂等：只在当前属性不符时执行）
//
// 与 schemaMigrations（只负责「新增列」）不同，这里处理「列已存在但默认值
// /可空性不对」的情况——典型就是 context_budget_chars 曾经 NOT NULL
// DEFAULT 18000，导致新建源自动带上一个凭空设定的字符预算。
type schemaColumnFix struct {
	Table  string
	Column string
	// Want 期望的属性描述（用于判断是否需要改，避免每次启动都 ALTER）
	Want string
	DDL  string
	Why  string
}

var schemaColumnFixes = []schemaColumnFix{
	{
		Table: "api_sources", Column: "context_budget_chars",
		Want: "YES",
		DDL:  "int(11) DEFAULT NULL COMMENT '发上游前消息字符预算（NULL/0=不裁剪，由上游决定）'",
		Why: "字符预算取决于上游实际能收多少，各家差别很大，不应有内置默认值；" +
			"留空=不裁剪才是正确默认，发现问题再由管理员手工填",
	},
}
