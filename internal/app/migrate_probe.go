// 迁移用的「结构探测」辅助函数（表/列/索引是否存在、重复错误识别）。
//
// 从 migrate_part3.go 拆出（原文件 205 行，超 200 行硬上限）。
//
// 这一组的返回值语义必须成对理解，它们决定「查不到时该不该继续做」：
//   tableExists / columnExists / indexExists —— 查不到当**不存在**，
//     让调用方去执行幂等 DDL（CREATE IF NOT EXISTS / ADD COLUMN + 1060 兜底）。
//     反过来（查不到当存在）会让真正的缺表缺列被永久跳过，且失败计数不增加，
//     迁移标记照写成功版本号 —— 实测就是这么丢过一次 request_logs.is_admin_test。
//   columnNullable —— 查不到当**已符合期望**，因为它的兜底动作是多余 MODIFY。
//
// 关联：migrate_part3.go（调用方）、migrate.go（迁移项定义）。
package app

import (
	"log"
	"strings"
)

// tableExists 表是否存在
func (a *App) tableExists(table string) bool {
	row, err := a.DB.QueryRow(
		"SELECT COUNT(*) c FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?",
		table)
	if err != nil || row == nil {
		// 查不到时按「不存在」处理，让调用方去执行 CREATE TABLE IF NOT EXISTS。
		// IF NOT EXISTS 本身就是幂等的，多执行一次无害；而按「存在」处理会让
		// 真正的缺表被永久跳过（同 columnExists 的教训，见其注释）。
		return false
	}
	return intOf(row, "c") > 0
}

// columnNullable 该列是否允许 NULL
//
// 查不到时返回 true（按「已符合期望」处理）：这里的调用方是「列属性修正」，
// 修正的代价是额外一条 MODIFY；而误判「需要修正」会白改一次表结构。
// 与 columnExists 的取舍方向相反，因为两处的兜底动作代价不同：
// 漏加列是功能缺失（必须做），多改一次可空性是幂等无害（可以少做）。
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
//
// 注意返回值语义（2026-11-26 修）：查不到时**必须返回 false**（视为不存在），
// 让调用方去执行 ADD COLUMN。ADD 是幂等的——列已存在时数据库回 1060，
// 由调用方识别为「已存在」并跳过，而不是把错误计成失败。
//
// 早期这里查不到就返回 true（「按存在处理」），实测后果（2026-11-26 加
// request_logs.is_admin_test 时踩到）：
//   · 一次 information_schema 查询超时 → 返回 true → 整条迁移被跳过，
//     但**失败计数不增加**，于是迁移标记照写成功版本号
//   · 列永远加不上，且下次启动因为版本号已推进不再重试 → 静默缺列
//
// 也就是说「查不到当存在」既掩盖了失败，又让迁移永久漏做。
// 现在改成「查不到当不存在」，靠 ADD 的幂等性兜底，最坏情况是多发一条
// 无害的 ALTER；而真正的权限/连接问题会在 ALTER 阶段以明确错误暴露。
func (a *App) columnExists(table, column string) bool {
	row, err := a.DB.QueryRow(
		`SELECT COUNT(*) c FROM information_schema.columns
		 WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?`,
		table, column)
	if err != nil || row == nil {
		return false
	}
	return intOf(row, "c") > 0
}

// indexExists 索引是否存在
//
// 语义同 columnExists：查不到当不存在，由 CREATE INDEX 的 1061 兜底。
func (a *App) indexExists(table, name string) bool {
	row, err := a.DB.QueryRow(
		`SELECT COUNT(*) c FROM information_schema.statistics
		 WHERE table_schema = DATABASE() AND table_name = ? AND index_name = ?`,
		table, name)
	if err != nil || row == nil {
		return false
	}
	return intOf(row, "c") > 0
}

// isDuplicateSchemaErr 是否为「对象已存在」类错误（可安全忽略）
//
// MySQL 错误码：1060 = Duplicate column name，1061 = Duplicate key name，
// 1050 = Table already exists。这三类都表示目标状态已达成，
// 不是迁移失败——尤其在 columnExists 查询失败后重试的场景下必然出现。
func isDuplicateSchemaErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "error 1060") ||
		strings.Contains(msg, "error 1061") ||
		strings.Contains(msg, "error 1050") ||
		strings.Contains(msg, "Duplicate column name") ||
		strings.Contains(msg, "Duplicate key name") ||
		strings.Contains(msg, "already exists")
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

// addColumn 加一列（带锁等待保护与「已存在」兜底）
//
// 返回 true 表示目标状态已达成（加成功 或 本来就有），false 表示真失败。
//
// 为什么需要专门的保护（2026-11-26 实测）：
//
//	ALTER TABLE 需要表的 MDL 锁，而线上服务正在持续写 request_logs。
//	本机 MySQL 的 lock_wait_timeout = 31536000（一年！），于是：
//	  · 服务端挂起等锁（可能几分钟到几小时）
//	  · 客户端 readPacket 的 5 秒超时先到 → 报 "i/o timeout"
//	  · **但 ALTER 其实在后台继续并最终成功** → 列加上了
//	  · 代码把这次当失败 → failed++ → 迁移标记不推进
//	  · 下次启动 columnExists 说「已有」→ 跳过 → 标记仍不推进
//	表现就是「列明明加了，日志却一直报失败，版本号永远落后」。
//
// 解决：这条会话先把自己的锁等待压到 5 秒，让「等不到锁」快速失败并
// 给出可读原因，而不是让客户端超时后与后台 ALTER 状态错位。
// 加列失败不阻断启动（启动日志会写明原因），下次重启会重试。
// addColumn 加一列（不设置超时，等待 MySQL 自己完成）
//
// 返回 true 表示目标状态已达成（加成功 或 本来就有），false 表示真失败。
//
// 为什么不设置超时（2026-11-26）：ALTER TABLE 在大表上是「重建整表」，
// 用生产库实测时 request_logs 数据量 1.2GB，加一列的 ALTER 要跑几十秒，
// 任何客户端超时都会导致「列加上了但代码认为失败、迁移标记永不推进」的错位。
// 这里让它阻塞等待 MySQL 完成，确保状态一致。
func (a *App) addColumn(c schemaColumn) bool {
	sql := "ALTER TABLE `" + c.Table + "` ADD COLUMN `" + c.Column + "` " + c.DDL
	// 不设置超时，等待 MySQL 自己完成 ALTER TABLE
	_, _, err := a.DB.Exec(sql)
	if err != nil {
		// 1060「列已存在」不算失败：columnExists 可能因瞬时故障误判，
		// 此时目标状态其实已达成，计成失败会让迁移标记永远推进不了。
		if isDuplicateSchemaErr(err) {
			return true
		}
		log.Printf("migrate: 加列 %s.%s 失败（影响：%s）: %v", c.Table, c.Column, c.Why, err)
		return false
	}
	return true
}
