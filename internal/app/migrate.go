// 幂等自动迁移：只做新增表 / 新增列 / 新增索引，从不 DROP/MODIFY/RENAME。
// 单条失败仅告警不阻断启动；成功后写 settings 标记，启动只比对一次版本。
package app

import (
	"hash/fnv"
	"log"
	"strconv"
)

// migrateMarkKey settings 键：已完成迁移的标记值（版本号 + 清单指纹）
const migrateMarkKey = "schema_migration_version"

// currentSchemaVersion 本代码期望的迁移版本：每新增一条迁移就 +1（单调递增）。
// currentSchemaVersion 本代码期望的迁移版本：每新增一条迁移就 +1（单调递增）。
// 2026-12-25 追加：阶段 5 估算器/模型能力/原文保留 3 表 + request_logs 诊断补列。
// 2026-12-26 追加：阶段 6 对账域（reconciliation_runs / finance_anomalies）。
// 2026-12-26 追加：阶段 8 可观测性（request_logs 指标补列 + metrics_*/alert*/log_archive_index 6 表）。
const currentSchemaVersion = 2026122604

// migrationMark 迁移标记值 = 版本号 + 迁移清单指纹（2026-12-05 线上事故后加）。
// 指纹覆盖清单内容，忘记 bump 版本号也能自愈；只取表名列名不取 DDL 全文。
func migrationMark(cols []schemaColumn, indexes []schemaIndex, tables []string) string {
	h := fnv.New64a()
	for _, sql := range tables {
		h.Write([]byte(tableNameOfCreate(sql) + "|"))
	}
	for _, c := range cols {
		h.Write([]byte(c.Table + "." + c.Column + "|"))
	}
	for _, i := range indexes {
		h.Write([]byte(i.Table + "." + i.Name + "|"))
	}
	return Itoa(currentSchemaVersion) + ":" + strconv.FormatUint(h.Sum64(), 16)
}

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

// schemaMigrationsCore 核心列清单见 migrate_corecols.go：清单是数据，
// 版本标记 / 指纹 / 执行逻辑留在本文件与 migrate_part3.go，两者分开维护。
// 新增一条迁移后不需要改本文件的结构，但要记得把 currentSchemaVersion +1
// （指纹会兜住忘记 bump 的情况，版本号仍要人读得到进度）。

// ---- 合并自 migrate_part2.go ----

// 本文件由 migrate.go 按职责拆分而来（原文件超 200 行硬上限）。

// schemaMigrationTables 需要整表新建的迁移（IF NOT EXISTS，无数据破坏风险）
// 详细决策记录已移入知识库与提交说明。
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

	// user_extra_grants 建表语句已于 2026-11-27 **移除**（不是注释掉）。
	// 详细决策记录已移入知识库与提交说明。

	// user_extra_grant_batches：额外额度**按批次**分别记账（2026-11-25）。
	// 详细决策记录已移入知识库与提交说明。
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
	// 详细决策记录已移入知识库与提交说明。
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
	// 详细决策记录已移入知识库与提交说明。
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
		// 详细决策记录已移入知识库与提交说明。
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

// ---- 合并自 migrate_part3.go ----

// 本文件由 migrate.go 按职责拆分而来（原文件超 200 行硬上限）。

// RunMigrations 执行幂等迁移（启动时若检测到版本落后则执行一次）
// 详细决策记录已移入知识库与提交说明。
func (a *App) RunMigrations() {
	// 版本比对：**以数据库为唯一权威**，Redis 只是加速缓存。
	// 详细决策记录已移入知识库与提交说明。
	allTables := make([]string, 0, len(schemaMigrationTables)+len(schemaMigrationAuditTables)+len(schemaMigrationContribTables)+len(schemaMigrationPayTables)+len(schemaMigrationProductsTables)+len(schemaMigrationTierPlanTables)+len(schemaMigrationRefundTables)+len(schemaMigrationNoticeAckTables)+len(schemaMigrationBanTicketTables)+len(schemaMigrationExperienceTables)+len(schemaMigrationInviteTables))
	allTables = append(allTables, schemaMigrationTables...)
	allTables = append(allTables, schemaMigrationAuditTables...)
	allTables = append(allTables, schemaMigrationContribTables...)
	// 在线支付订单表（migrate_orders.go）
	allTables = append(allTables, schemaMigrationPayTables...)
	// 商品表（migrate_products.go）：库存靠行锁扣减，见 productstock.go
	allTables = append(allTables, schemaMigrationProductsTables...)
	// 档位月卡（migrate_tierplans.go）：与额度包独立，见 tierplan.go
	allTables = append(allTables, schemaMigrationTierPlanTables...)
	// 退款申请单（migrate_refunds.go）：人工审核 + 全程留痕，见 refund_apply.go
	allTables = append(allTables, schemaMigrationRefundTables...)
	// 条款确认留痕（noticeacks.go）：格式条款「显著提示 + 主动确认」的证据，见 usernotice_ack.go
	allTables = append(allTables, schemaMigrationNoticeAckTables...)
	// API 权限暂停 + 工单（migrate_bans_tickets.go）：内容安全命中后只停 API，不封账号
	allTables = append(allTables, schemaMigrationBanTicketTables...)
	allTables = append(allTables, schemaMigrationExperienceTables...)
	// 邀请机制（migrate_invite.go）：返利流水 + 注册赠包凭证
	allTables = append(allTables, schemaMigrationInviteTables...)

	// 迁移项按职责分散在多个文件（migrate.go 的 Core + 各专项文件），
	// 这里按固定顺序合并执行：顺序只影响日志先后，不影响结果（全部幂等）。
	allCols := make([]schemaColumn, 0, len(schemaMigrationsCore)+len(schemaMigrationsRelayPkg))
	allCols = append(allCols, schemaMigrationsCore...)
	allCols = append(allCols, schemaMigrationsRelayPkg...)

	sig := migrationMark(allCols, schemaMigrationIndexes, allTables)
	a.schemaTarget = sig
	markKey := "migrate:" + migrateMarkKey
	if a.SettingGet(migrateMarkKey, "") == sig {
		a.Redis.SetEX(markKey, 3600, sig)
		a.recordSchemaMigration("data_migrated", sig)
		// 结构已是最新时也要跑阶段 3 回填：已有库升级后回填标记可能未落（上次部分失败
		// 或回滚脚本清掉），不提前返回，由回填内部的 settings 标记保证只跑一次。
		a.MigrateP3Backfill()
		// 阶段 5 回填同理：结构已最新也要跑一次（幂等标记 p5_backfill_v1）。
		a.MigrateContextCenterBackfill()
		// 阶段 6 旧批次迁移（幂等标记 grantbatch_tokenplan_migration_v1）：
		// 结构已最新也要跑一次，失败只记日志（下次启动重试，分录幂等键防重）。
		a.runGrantBatchMigration()
		return
	}
	// 走到这里说明 DB 标记落后：无论 Redis 说什么都必须重新执行迁移。
	// 顺带清掉 Redis 里的陈旧标记，避免下次启动又被它误导。
	a.Redis.Del(markKey)

	failed := 0

	for _, sql := range allTables {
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

	for _, c := range allCols {
		if a.columnExists(c.Table, c.Column) {
			continue
		}
		if a.addColumn(c) {
			continue
		}
		failed++
	}

	for _, idx := range schemaMigrationIndexes {
		if a.indexExists(idx.Table, idx.Name) {
			continue
		}
		if _, _, err := a.DB.Exec(idx.SQL); err != nil {
			// 索引重复（1061）等一律降级为告警：索引只影响性能，不影响正确性
			if isDuplicateSchemaErr(err) {
				continue
			}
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

	// pay_url 扩容单独走 information_schema 长度判断：
	// schemaColumnFixes 只比较可空性，表达不了「varchar 长度不够」。
	if !a.fixPayURLLength() {
		failed++
	}

	if failed == 0 {
		// 标记只在全部成功时写：有失败项则下次启动重试（失败项都是幂等的）
		if err := a.SettingPut(migrateMarkKey, sig); err == nil {
			a.Redis.SetEX(markKey, 3600, sig)
		}
		// 数据迁移（历史赠送卡密 → 批次）：幂等，只在结构迁移全成功时跑一次
		a.GrantBatchMigrateLegacy()
		// 额外额度老表 user_extra_grants 已于 2026-11-27 正式下线：
		// 建表语句已删、本搬迁调用也已删（见 migrate_part2.go 与 grantmigrate.go）。
		// 继续调用只会在每次启动时白读一次不存在的表。
		// 资金审计账本回填（幂等，按 balance_log_id 去重）：
		// balance_logs 会按保留期清理，不回填则历史资金事件会永久丢失。
		if n := a.AuditBackfillFromBalanceLogs(); n > 0 {
			log.Printf("migrate: 资金审计账本已回填 %d 条历史资金事件", n)
		}
		// 历史额度批次回填订单号（幂等，只填 NULL）：退款要按订单号反查批次，
		// 而老批次只把订单号写在 remark 的展示句里。匹配不到就留空，
		// 退款时由审核人人工指定金额（见 refund_batch.go 的说明）。
		a.RefundBackfillBatchOrderNo()
		// 结构迁移成功先留一条（幂等）；数据迁移跑完再覆盖为 data_migrated，
		// 读 name 即可判断结构迁移已过、数据迁移是否跑完。
		a.recordSchemaMigration("schema_migrated", sig)
		// 额度单位换算为原始 token（幂等，settings 标记 token_unit_raw_v1）。
		//
		// 必须排在其它数据迁移**之前**：它改的是「额度数字代表什么」，
		// 后面所有读额度的逻辑（等级判定之外的展示、退款核算）都假定
		// 这个量纲已经是新的。排在后面会让启动日志里出现两套数字。
		if ran, n, err := a.MigrateTokenUnitToRaw(); err != nil {
			log.Printf("migrate: 额度单位换算失败（下次启动重试）: %v", err)
		} else if ran {
			log.Printf("migrate: 额度单位已换算为原始 token（缓存不再打折），共调整 %d 份额度批次", n)
		}
		a.recordSchemaMigration("data_migrated", sig)
		// 先修正按量挂牌价，再重算包额度：两者必须使用同一套峰价。
		if ran, n, err := a.MigratePlanPeakPriceOfficial80(); err != nil {
			log.Printf("migrate: DeepSeek 峰价修正失败（下次启动重试）: %v", err)
		} else if ran && n > 0 {
			log.Printf("migrate: DeepSeek 峰价已修正为官方八折，共更新 %d 条", n)
		}
		a.migratePlanBaseUnits()
		// 等级压缩：五级 → 四级（幂等，settings 标记 level_compact_v1）。
		//
		// 必须在结构迁移之后：它改的是 users.level 的值，而 level 列本来就存在，
		// 但 is_contributor 列要先加上，迁移逻辑才有一致的语义基础。
		if ran, n, err := a.MigrateLevelCompact(); err != nil {
			log.Printf("migrate: 等级压缩迁移失败（下次启动重试）: %v", err)
		} else if ran {
			log.Printf("migrate: 等级已压缩为四级（初级/中级/高级/最高），共调整 %d 个用户", n)
		}
		// 等级两级化：四级 → 免费/付费（幂等，settings 标记 level_binary_v1）。
		//
		// 必须排在 MigrateLevelCompact 之后：先让旧数据归一到 0..3，
		// 再压成 0/1。两者顺序其实无关（见 migrate_levelbinary.go 的论证），
		// 但「先归一、再压缩」更符合直觉，将来加第三级压缩时也自然顺延。
		if ran, n, err := a.MigrateLevelBinary(); err != nil {
			log.Printf("migrate: 等级两级化迁移失败（下次启动重试）: %v", err)
		} else if ran {
			log.Printf("migrate: 等级已压成两级（免费/付费），共调整 %d 个用户", n)
		}
		// 等级恒定为一 + 回填可建密钥档位（幂等，settings 标记 user_tier_level1_v1）。
		// 详细决策记录已移入知识库与提交说明。
		if ran, n, err := a.MigrateUserTierLevel(); err != nil {
			log.Printf("migrate: 等级恒为一迁移失败（下次启动重试）: %v", err)
		} else if ran {
			log.Printf("migrate: 等级已恒为一，回填可建密钥档位 %d 个用户", n)
		}
		// 反代档位并入最高档（幂等，settings 标记 tier_relay_merge_v1）。
		//
		// 反代不再是第五档：源档位只有 0/1/2/3。存量 tier=4 改写成 3，
		// 否则列表页会继续显示一个前端已经没有的档位名。
		if ran, n, err := a.MigrateTierRelayToMax(); err != nil {
			log.Printf("migrate: 反代档位合并迁移失败（下次启动重试）: %v", err)
		} else if ran {
			log.Printf("migrate: 反代档位已并入最高档，共调整 %d 个源", n)
		}
		// 密钥档位收敛为单档位（幂等，settings 标记 key_tier_single_v1）。
		//
		// 2026-12-04：密钥不再支持多档位混用，一把密钥只属于一个档位。
		// 存量多档位密钥降为「勾选的最高档」（不丢权限，只收窄）。
		// 见 keytier_single.go 与 migrate_keytier_single.go。
		if ran, n, err := a.MigrateKeyTierSingle(); err != nil {
			log.Printf("migrate: 密钥单档位迁移失败（下次启动重试）: %v", err)
		} else if ran {
			log.Printf("migrate: 密钥档位已收敛为单档位，共调整 %d 把密钥", n)
		}
		// 计费方式回填（幂等，settings 标记 billing_mode_v1）。
		//
		// 2026-12-08：把「锁定档位」原本隐含的「走余额」显式写成「按量付费」，
		// 保证升级前后扣费口袋不变。见 migrate_billmode.go。
		if ran, n, err := a.MigrateBillingMode(); err != nil {
			log.Printf("migrate: 计费方式回填失败（下次启动重试）: %v", err)
		} else if ran {
			log.Printf("migrate: 计费方式已回填 %d 把锁定档位的密钥为按量付费", n)
		}
		// 反代密钥类型退场（幂等，settings 标记 key_relay_retire_v1）。
		//
		// 2026-12-12：反代已并入最高档，key_type=6 不再有任何语义，
		// 清成按自身档位推导的常规类型。见 migrate_keyrelay_retire.go。
		if ran, n, err := a.MigrateKeyRelayRetire(); err != nil {
			log.Printf("migrate: 反代密钥类型退场失败（下次启动重试）: %v", err)
		} else if ran {
			log.Printf("migrate: 反代密钥类型已退场，共改写 %d 把密钥", n)
		}
	}
	// 阶段 3 数据回填（幂等，settings 标记 p3_backfill_v1）：默认供应商、渠道归属、
	// 账号标识、别名绑定展开。放在结构迁移之后与失败分支之外：已有库即使
	// 结构迁移标记已是最新版本也要执行一次（缺表/缺列由回填内部安全跳过）。
	a.MigrateP3Backfill()
	// 阶段 5 数据回填（幂等，settings 标记 p5_backfill_v1）：默认估算器系数、
	// 模型能力回填。同样放在结构迁移之后与失败分支之外。
	a.MigrateContextCenterBackfill()
	// 阶段 6 价格版本 v1 种子（幂等，settings 标记 p6_price_seed_v1）：把
	// 当前挂牌价冻结为 price_versions v1 + price_rules_v2，供 billingv2.Resolve
	// 使用。结构迁移之后才可执行。
	a.MigrateBillingV2PriceSeed()
	// 阶段 6 四级资源池种子（幂等 INSERT IGNORE）：TokenPlan 域的池字典。
	if err := a.SeedResourcePools(); err != nil {
		log.Printf("migrate: 资源池种子写入失败（下次启动重试）: %v", err)
	}
	// 阶段 7 RBAC 内置角色种子（幂等；已有权限不覆盖）：super_admin/operator/
	// finance/readonly 四个系统角色。放在结构迁移之后：admin_roles 表可能刚建。
	if n, err := a.EnsureBuiltinRoles(); err != nil {
		log.Printf("migrate: RBAC 内置角色种子写入失败（下次启动重试）: %v", err)
	} else if n > 0 {
		log.Printf("migrate: RBAC 内置角色已补齐 %d 个", n)
	}
	// 阶段 6 旧批次迁移（幂等标记 grantbatch_tokenplan_migration_v1）：
	// 把 user_grant_batches 剩余额度转成账本调整分录并关闭旧扣费入口。
	// 失败只记日志不阻断启动；已完成时内部提前返回。
	a.runGrantBatchMigration()
	// 清掉可能残留的 L1/L2 源缓存：新增列后旧缓存里的 source map 不含它，
	// 读配额配置时会一直拿到零值，表现得像「设置没生效」。
	a.CacheClear("sources")
}
