// 本文件由 migrate.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"log"
)

// RunMigrations 执行幂等迁移（启动时若检测到版本落后则执行一次）
//
// 三条安全边界：
//  1. 版本已是当前值 → 立即返回，不做任何查询（正常启动零开销）
//  2. 全部是「确保存在」语义，重复执行结果一致
//  3. 任何一步失败只 log，不返回错误（不阻断启动）
func (a *App) RunMigrations() {
	// 版本比对：**以数据库为唯一权威**，Redis 只是加速缓存。
	//
	// 早期实现先看 Redis、命中就直接 return（2026-11-26 修）：
	//
	//	if v, err := a.Redis.Get(markKey); err == nil && v == itoa(currentSchemaVersion) { return }
	//
	// 实测后果：手工回退一次迁移（改 DB 版本号重跑）时，Redis 里仍是旧的成功
	// 标记 → 迁移被永久跳过，且**没有任何日志**，表现为「代码改了、列就是不加」。
	// 更糟的是它不只影响手工回退：任何一次「DB 写标记成功、Redis 写标记也成功，
	// 但随后 DB 被还原（备份回滚/换库）」的场景都会踩到。
	//
	// 现在：以 DB 为准，Redis 仅用于「DB 也确认完成后」的短期免查缓存。
	// 清单必须先建好：标记值要覆盖「清单内容」，比对才有意义。
	//
	// 建表清单 = 核心表 + 资金审计账本（auditschema.go）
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
	markKey := "migrate:" + migrateMarkKey
	if a.SettingGet(migrateMarkKey, "") == sig {
		a.Redis.SetEX(markKey, 3600, sig)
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
		//
		// **必须排在 MigrateLevelBinary 之后**：它要读「两级化之后」的 level
		// 来区分原付费用户（level>=1 → key_tier_level=3）与原免费用户
		// （level=0 → 保持 0）。顺序反了会把所有人当成付费用户回填。
		// 见 migrate_usertier_level1.go 的说明。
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
	// 清掉可能残留的 L1/L2 源缓存：新增列后旧缓存里的 source map 不含它，
	// 读配额配置时会一直拿到零值，表现得像「设置没生效」。
	a.CacheClear("sources")
}
