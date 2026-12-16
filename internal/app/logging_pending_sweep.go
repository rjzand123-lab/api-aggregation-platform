// 卡死的「进行中」日志行清理：进程中途退出/客户端断开会留下永远 status=2 的行。
//
// 超时取 30 分钟而非几秒：真实长请求可跑十几分钟，阈值太短会把正在正常跑的
// 请求标成失败（钱已扣却显示失败），比留着不动更糟。
package app

import (
	"log"
	"time"
)

// pendingLogStaleAfter 判「卡死」的时长（见文件头：必须远大于真实最长请求）
const pendingLogStaleAfter = 30 * 60

// SweepStalePendingLogs 把放了太久仍停在「进行中」的行标成失败，返回处理行数

// 判据用 pending_at（入口写入时刻），不是 created_at：两者在正常路径上相同，
// 但 pending_at 是本功能专用的字段，语义不会被别处改动牵连。
func (a *App) SweepStalePendingLogs() int {
	if a == nil || a.DB == nil {
		return 0
	}
	cutoff := a.Now().Add(-time.Duration(pendingLogStaleAfter) * time.Second).Format("2006-01-02 15:04:05")
	n, _, err := a.DB.Exec(
		"UPDATE request_logs SET status = ?, error_message = ? WHERE status = ? AND pending_at < ?",
		LogStatusFail, "请求未正常收尾（进程重启或客户端中途断开），已按失败标记",
		LogStatusPending, cutoff)
	if err != nil {
		log.Printf("[log] 清理卡死的进行中日志失败：%v", err)
		return 0
	}
	if n > 0 {
		log.Printf("[log] 已把 %d 条卡死的「进行中」日志标记为失败", n)
	}
	return int(n)
}
