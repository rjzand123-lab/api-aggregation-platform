// 本文件由 migrate.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"log"
	"strings"
)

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
		// 额外额度老表 → 多批次新表（幂等，只搬新表里还没有的用户）
		a.GrantBatchMigrateExtra()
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
