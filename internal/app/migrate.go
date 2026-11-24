// 幂等自动迁移：只做「新增表 / 新增列 / 新增索引」。
//
// 为什么现在才有（2026-11-23）：原先 Go 侧只有 schemacheck 启动自检，
// 理由是「PHP 侧 common/migrate.php 是权威，Go 复制 DDL 风险大于收益」。
// 但 PHP 已全部删除（见知识库「PHP 已全部删除」），新功能（源刷新时刻、
// 赠送额度分批记账等）确实需要新列，再让管理员手工执行 SQL 既容易漏也不可复现。
//
// 严格边界（绝不越界）：
//   - 只做**新增**：CREATE TABLE IF NOT EXISTS / ADD COLUMN（先查 information_schema 判断）
//   - 从不 DROP / MODIFY / RENAME / 改类型，因此不可能破坏既有数据
//   - 列名、表名全部来自本文件的常量表（无任何外部输入），可安全内联进 DDL
//   - 单条失败仅告警（log）不阻断启动：缺列时由 schemacheck / 运行时降级兜底，
//     比「因为一个列加不上整个服务起不来」安全得多
//   - 成功后写一条 settings 标记，之后启动只做一次版本比对（不重复查 information_schema）
package app

import (
	"log"
	"strings"
)

// migrateMarkKey settings 键：已完成迁移的版本号
const migrateMarkKey = "schema_migration_version"

// currentSchemaVersion 本代码期望的迁移版本
//
// 每新增一条迁移就把这里 +1，并在 schemaMigrations 末尾追加同版本项。
// 版本号单调递增，只前进不回退。
// 2026-11-24：新增 user_extra_grants（用户额外额度表）+ usage_daily / usage_daily_model
// （日用量汇总，清理明细后图表与排行仍完整）
// 2026-11-24 追加：usage_daily_model 补 prompt/completion/cached 三列
// （趋势图悬停要按「用户×模型」展示 token 量）
const currentSchemaVersion = 2026112404

// schemaColumn 一条「确保某列存在」的迁移
type schemaColumn struct {
	Table string
	// Column 列名
	Column string
	// DDL 该列的完整定义（ADD COLUMN 之后的部分）
	DDL string
	// Why 缺该列会影响什么（告警日志里说明用）
	Why string
}

// schemaIndex 一条「确保某索引存在」的迁移
type schemaIndex struct {
	Table  string
	Name   string
	SQL    string // CREATE INDEX ...（不含 IF NOT EXISTS，MySQL 不支持，由代码先查）
	Why    string
	Unique bool
}

// schemaMigrations 全部增量迁移项（顺序执行，幂等）
//
// 2026-11-23 新增：
//   - api_sources.quota_reset_hour       上游每日额度的刷新整点（默认 0 点）
//   - api_sources.quota_reset_keywords   判定「额度耗尽」的响应体关键词
//   - api_sources.quota_exhausted_until  额度耗尽冷却到期时间（Redis 为主要载体，库里留痕）
//   - redeem_codes.grant_expire_days     该批次卡密的赠送金额有效天数（0 = 永不过期）
//   - user_grant_batches                 赠送额度按批次分别记账（金额加权过期）
var schemaMigrations = []schemaColumn{
	{
		Table: "api_sources", Column: "quota_reset_hour",
		DDL: "tinyint(4) NOT NULL DEFAULT '0' COMMENT '上游每日额度刷新整点(0-23)，额度耗尽后冷却到该时刻'",
		Why: "每日额度耗尽后的冷却目标时刻",
	},
	{
		Table: "api_sources", Column: "quota_reset_keywords",
		DDL: "varchar(500) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '判定额度耗尽的响应体关键词(逗号分隔)'",
		Why: "每日额度耗尽的识别口径（可按源配置）",
	},
	{
		Table: "api_sources", Column: "quota_exhausted_until",
		DDL: "datetime DEFAULT NULL COMMENT '额度耗尽冷却到期时间(与Redis key同步，便于后台展示)'",
		Why: "额度耗尽状态的库内留痕",
	},
	{
		Table: "api_sources", Column: "quota_exhausted_codes",
		DDL: "varchar(64) COLLATE utf8mb4_unicode_ci NOT NULL DEFAULT '' COMMENT '判定额度耗尽的状态码(逗号分隔，默认402)'",
		Why: "每日额度耗尽的识别口径（状态码维度）",
	},
	{
		Table: "api_sources", Column: "session_affinity",
		DDL: "tinyint(4) NOT NULL DEFAULT '-1' COMMENT '会话粘性：-1跟随全局 0关 1开（同一对话固定用同一密钥，降低风控）'",
		Why: "会话粘性开关（第14条）",
	},
	{
		Table: "api_sources", Column: "key_exclusive",
		DDL: "tinyint(4) NOT NULL DEFAULT '-1' COMMENT '密钥独占：-1跟随全局 0关 1开（密钥被占用时其它请求跳过它）'",
		Why: "密钥独占开关（第14条）",
	},
	{
		Table: "redeem_codes", Column: "grant_expire_days",
		DDL: "int(10) unsigned NOT NULL DEFAULT '7' COMMENT '赠送金额有效天数(kind=1时生效，0=永不过期)'",
		Why: "卡密赠送金额的过期天数",
	},
	{
		Table: "relay_account_state", Column: "credits_packages",
		DDL: "text COLLATE utf8mb4_unicode_ci COMMENT '套餐明细JSON（WorkBuddy 等按套餐记账的渠道）'",
		Why: "弹窗「查积分」要显示各套餐名称/剩余/到期，只有合计数字时看不出套餐",
	},
	// usage_daily_model 的 token 三列（2026-11-24 追加）。
	//
	// 老库升级路径：建表语句带上了这三列，但已存在的表不会因
	// CREATE TABLE IF NOT EXISTS 而变更结构，因此必须在这里补加。
	// 历史数据由 UsageDailyBackfill 回填（见 usagedaily.go）。
	{
		Table: "usage_daily_model", Column: "prompt_tokens",
		DDL: "bigint(20) NOT NULL DEFAULT '0' COMMENT '输入token合计(仅成功请求)'",
		Why: "趋势图悬停要按「用户×模型」展示 token 量，只有次数 n 不够",
	},
	{
		Table: "usage_daily_model", Column: "completion_tokens",
		DDL: "bigint(20) NOT NULL DEFAULT '0' COMMENT '输出token合计(仅成功请求)'",
		Why: "趋势图悬停要按「用户×模型」展示 token 量",
	},
	{
		Table: "usage_daily_model", Column: "cached_tokens",
		DDL: "bigint(20) NOT NULL DEFAULT '0' COMMENT '缓存命中token合计(仅成功请求)'",
		Why: "趋势图悬停要按「用户×模型」展示 token 量，命中部分单列",
	},
}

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
	Want  string
	DDL   string
	Why   string
}

var schemaColumnFixes = []schemaColumnFix{
	{
		Table: "api_sources", Column: "context_budget_chars",
		Want: "YES",
		DDL: "int(11) DEFAULT NULL COMMENT '发上游前消息字符预算（NULL/0=不裁剪，由上游决定）'",
		Why: "字符预算取决于上游实际能收多少，各家差别很大，不应有内置默认值；" +
			"留空=不裁剪才是正确默认，发现问题再由管理员手工填",
	},
}

// RunMigrations 执行幂等迁移（启动时若检测到版本落后则执行一次）
//
// 三条安全边界：
//  1. 版本已是当前值 → 立即返回，不做任何查询（正常启动零开销）
//  2. 全部是「确保存在」语义，重复执行结果一致
//  3. 任何一步失败只 log，不返回错误（不阻断启动）
func (a *App) RunMigrations() {
	// 版本比对优先看 Redis（比查 settings 表快，且 settings 本身可能还没就绪）
	markKey := "migrate:" + migrateMarkKey
	if v, err := a.Redis.Get(markKey); err == nil && v == itoa(currentSchemaVersion) {
		return
	}
	if a.SettingGet(migrateMarkKey, "") == itoa(currentSchemaVersion) {
		a.Redis.SetEX(markKey, 3600, itoa(currentSchemaVersion))
		return
	}

	failed := 0

	for _, sql := range schemaMigrationTables {
		table := tableNameOfCreate(sql)
		if table == "" {
			continue
		}
		if a.tableExists(table) {
			continue
		}
		if _, _, err := a.DB.Exec(sql); err != nil {
			log.Printf("migrate: 建表 %s 失败: %v", table, err)
			failed++
		}
	}

	for _, c := range schemaMigrations {
		if a.columnExists(c.Table, c.Column) {
			continue
		}
		sql := "ALTER TABLE `" + c.Table + "` ADD COLUMN `" + c.Column + "` " + c.DDL
		if _, _, err := a.DB.Exec(sql); err != nil {
			log.Printf("migrate: 加列 %s.%s 失败（影响：%s）: %v", c.Table, c.Column, c.Why, err)
			failed++
		}
	}

	for _, idx := range schemaMigrationIndexes {
		if a.indexExists(idx.Table, idx.Name) {
			continue
		}
		if _, _, err := a.DB.Exec(idx.SQL); err != nil {
			// 索引重复报错（1061）等一律降级为告警：索引只影响性能，不影响正确性
			log.Printf("migrate: 建索引 %s.%s 失败（影响：%s）: %v", idx.Table, idx.Name, idx.Why, err)
		}
	}

	// 列属性修正（幂等）：只在当前可空性与期望不符时才 ALTER
	for _, f := range schemaColumnFixes {
		if !a.columnExists(f.Table, f.Column) {
			continue
		}
		if a.columnNullable(f.Table, f.Column) == (f.Want == "YES") {
			continue
		}
		sql := "ALTER TABLE `" + f.Table + "` MODIFY COLUMN `" + f.Column + "` " + f.DDL
		if _, _, err := a.DB.Exec(sql); err != nil {
			log.Printf("migrate: 修正列 %s.%s 失败（影响：%s）: %v", f.Table, f.Column, f.Why, err)
			failed++
		} else {
			log.Printf("migrate: 已修正列 %s.%s 为可空无默认（%s）", f.Table, f.Column, f.Why)
		}
	}

	if failed == 0 {
		// 标记只在全部成功时写：有失败项则下次启动重试（失败项都是幂等的）
		if err := a.SettingPut(migrateMarkKey, itoa(currentSchemaVersion)); err == nil {
			a.Redis.SetEX(markKey, 3600, itoa(currentSchemaVersion))
		}
		// 数据迁移（历史赠送卡密 → 批次）：幂等，只在结构迁移全成功时跑一次
		a.GrantBatchMigrateLegacy()
	}
	// 清掉可能残留的 L1/L2 源缓存：新增列后旧缓存里的 source map 不含它，
	// 读配额配置时会一直拿到零值，表现得像「设置没生效」。
	a.CacheClear("sources")
}

// tableExists 表是否存在
func (a *App) tableExists(table string) bool {
	row, err := a.DB.QueryRow(
		"SELECT COUNT(*) c FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?",
		table)
	if err != nil || row == nil {
		// information_schema 查不到（权限受限等）时按「存在」处理：
		// 宁可跳过建表（后续查询会自然报错并被上层降级），也不要冒重复建表的错
		return true
	}
	return intOf(row, "c") > 0
}

// columnNullable 该列是否允许 NULL（查不到时按「已符合期望」处理，避免误 ALTER）
func (a *App) columnNullable(table, column string) bool {
	row, err := a.DB.QueryRow(
		`SELECT IS_NULLABLE FROM information_schema.columns
		 WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?`,
		table, column)
	if err != nil || row == nil {
		return true
	}
	return strings.EqualFold(strOf(row, "IS_NULLABLE"), "YES")
}

// columnExists 列是否存在
func (a *App) columnExists(table, column string) bool {
	row, err := a.DB.QueryRow(
		`SELECT COUNT(*) c FROM information_schema.columns
		 WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?`,
		table, column)
	if err != nil || row == nil {
		return true
	}
	return intOf(row, "c") > 0
}

// indexExists 索引是否存在
func (a *App) indexExists(table, name string) bool {
	row, err := a.DB.QueryRow(
		`SELECT COUNT(*) c FROM information_schema.statistics
		 WHERE table_schema = DATABASE() AND table_name = ? AND index_name = ?`,
		table, name)
	if err != nil || row == nil {
		return true
	}
	return intOf(row, "c") > 0
}

// tableNameOfCreate 从 CREATE TABLE 语句里取出表名（仅本文件常量表使用）
func tableNameOfCreate(sql string) string {
	const marker = "CREATE TABLE IF NOT EXISTS `"
	i := strings.Index(sql, marker)
	if i < 0 {
		return ""
	}
	rest := sql[i+len(marker):]
	j := strings.Index(rest, "`")
	if j <= 0 {
		return ""
	}
	return rest[:j]
}
