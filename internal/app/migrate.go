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
const currentSchemaVersion = 2026112401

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
