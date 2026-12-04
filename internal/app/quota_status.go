// 额度耗尽状态的可读文案（供后台渠道列表展示）。
//
// 单独成文件（2026-11-23）：quota.go 已含识别/冷却/回写三块职责，
// 这里只负责「把 quota_exhausted_until 列翻译成人话」，职责独立。
package app

import (
	"strconv"
	"strings"
	"time"
)

// QuotaStatusOf 源当前额度耗尽状态（供后台列表展示）
//
// 参数是**数据库行**（api_sources 的一行），不是 LoadSource 的 map：
// 列表投影那边拿到的是查询结果行，字段名与表列同名。
//
// 返回空串表示正常；否则是可读文案，如「额度耗尽，约 3 小时后恢复」。
func (a *App) QuotaStatusOf(row map[string]any) string {
	raw := strings.TrimSpace(strOf(row, "quota_exhausted_until"))
	if raw == "" {
		return ""
	}
	t, err := time.ParseInLocation("2006-01-02 15:04:05", raw, a.locOrUTC())
	if err != nil {
		return ""
	}
	now := a.Now()
	if !t.After(now) {
		return "" // 已过刷新时刻，视为正常
	}
	rem := t.Sub(now)
	switch {
	case rem >= time.Hour:
		return "额度耗尽，约 " + strconv.Itoa(int(rem.Hours())) + " 小时后恢复"
	case rem >= time.Minute:
		return "额度耗尽，约 " + strconv.Itoa(int(rem.Minutes())) + " 分钟后恢复"
	default:
		return "额度耗尽，即将恢复"
	}
}