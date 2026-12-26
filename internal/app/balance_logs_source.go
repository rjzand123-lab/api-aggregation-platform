// 阶段 6（6.8）流水读来源切换：balance_logs（旧表，15 天清理）↔ balance_logs_v2（长期账本，µ 元列）。
//
// v2 存在且有数据时读 v2，避免 15 天清理后用户看不到历史消费；本文件只回答「读哪张表」，
// 并把 v2 行按旧列名 + 元数值输出（amount_u → amount、balance_after_u → balance_after，字符串拼接不进 float）。
// 列名/单位差异只在 SQL 与格式化边界换算，调用方展示逻辑一行不改。详见 ADR 0006 §10。
package app

import "time"

// BalanceLogsReadSource 返回当前流水读来源表名：v2（存在且启用 v2 账本）或旧表。
//
// 旧表 balance_logs 会被 15 天清理删行，但双写关闭后旧表不再新增；读 v2
// 需要「v2 表存在且有数据」——两者任一不满足回退旧表（兼容首次上线窗口）。
func (a *App) BalanceLogsReadSource() string {
	if a == nil || a.DB == nil {
		return "balance_logs"
	}
	if !a.BillingV2Enabled() {
		return "balance_logs"
	}
	if a.tableExists("balance_logs_v2") {
		return "balance_logs_v2"
	}
	return "balance_logs"
}

// BalanceLogsSource 供 httpsrv 使用的读来源（带 30s 缓存，避免每次展示都查
// information_schema）。
func (a *App) BalanceLogsSource() string {
	if a == nil {
		return "balance_logs"
	}
	return a.readBalanceLogsSource()
}

// readSource caches the resolved source name briefly (process-wide L1, 30s):
// 每次展示查询都查 information_schema 太贵；表结构在运行期不变。
func (a *App) readBalanceLogsSource() string {
	if v, ok := a.l1.get("balance_logs_source"); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	src := a.BalanceLogsReadSource()
	a.l1.set("balance_logs_source", src, 30*time.Second)
	return src
}
