// 日志自动过期清理（请求日志 / 余额流水），保留天数可在系统设置里配置。
//
// 需求（2026-11-25）：所有日志默认 7 天后过期，余额流水默认 15 天过期，
// 两个天数都要能在管理后台「系统设置」里调整。
//
// 为什么做成定时任务而不是写库时顺手删：
//   - 写库路径是数据面热路径（每个请求都要 INSERT），在里面跑 DELETE 会
//     把「偶尔的清理成本」摊到「每一次请求」上，且无法限流、无法失败重试。
//   - 过期是「按天粒度」的事，每天跑一次足够；用日期标记保证幂等。
//
// 与现有「手动清理」（adminLogsPurge）的关系：
//
//	那个是管理员点按钮的即时操作（可指定任意天数，甚至清空全部）；
//	本文件是后台自动兜底。两者互不冲突，手动清理不影响自动过期的配置。
//
// 不清理什么：
//   - usage_daily / usage_daily_model / usage_totals（日汇总与累计）
//     这三张表是「清掉明细后图表历史仍在」的实现基础，删了等于抹掉报表。
//   - user_grant_batches（赠送批次）：它有自己按到期时间的清理语义，
//     与本文件的「日志保留期」是两回事，混在一起会误删未到期的额度。
package app

import (
	"log"
	"time"
)

// 日志保留期配置键（存 settings 表，管理员可在系统设置里改）
const (
	// SettingLogRetainDays 请求日志保留天数
	SettingLogRetainDays = "log_retain_days"
	// SettingBalanceLogRetainDays 余额流水保留天数
	SettingBalanceLogRetainDays = "balance_log_retain_days"
)

// 默认保留天数（需求指定）
const (
	DefaultLogRetainDays        = 7
	DefaultBalanceLogRetainDays = 15
)

// 保留期上下限
//
// 下限 1 天：0 或负数在语义上等于「不保留/全删」，那是危险操作，
// 不该由「填了个 0」意外触发——要清空请用手动清理按钮。
// 上限 3650 天（10 年）：防止填成极大值后「看似开启、实则永不清理」。
const (
	minRetainDays = 1
	maxRetainDays = 3650
)

// MinRetainDays 保留期下限（供管理端接口返回给前端渲染 min）
func MinRetainDays() int { return minRetainDays }

// MaxRetainDays 保留期上限
func MaxRetainDays() int { return maxRetainDays }

// LogRetainDays 当前生效的请求日志保留天数
func (a *App) LogRetainDays() int {
	return a.clampRetainDays(a.SettingInt(SettingLogRetainDays, DefaultLogRetainDays))
}

// BalanceLogRetainDays 当前生效的余额流水保留天数
func (a *App) BalanceLogRetainDays() int {
	return a.clampRetainDays(a.SettingInt(SettingBalanceLogRetainDays, DefaultBalanceLogRetainDays))
}

// clampRetainDays 夹到合法区间；越界一律回落到默认值而不是静默取极值，
// 避免「配置写错」被当成「管理员真的想设 1 天」。
func (a *App) clampRetainDays(n int) int {
	if n < minRetainDays || n > maxRetainDays {
		return DefaultLogRetainDays
	}
	return n
}

// PurgeExpiredRequestLogs 删除超过保留期的请求日志，返回删除行数
//
// 同时清理该时间点之前的载荷文件与分段表：
// 留着孤儿载荷文件既白占磁盘，也让「日志已过期」变成半真半假。
func (a *App) PurgeExpiredRequestLogs() int {
	if a.DB == nil {
		return 0
	}
	days := a.LogRetainDays()
	cutoff := a.Now().AddDate(0, 0, -days).Format("2006-01-02 15:04:05")
	// 分批删除（缺陷 #7）：此前一次 DELETE 删掉整段保留期的全部行，单事务
	// 几十万行会占着一个池连接跑几秒到几分钟，期间所有业务查询排队，还会
	// 波及同 goroutine 上的关单/补发货。现在每批 3000 行、批间让出 200ms，
	// 循环到删净；idx_created 让每批都走索引。
	const batchSize = 3000
	var affected int64
	for {
		n, _, err := a.DB.Exec(
			"DELETE FROM request_logs WHERE created_at < ? ORDER BY id LIMIT ?", cutoff, batchSize)
		if err != nil {
			log.Printf("请求日志自动过期失败（保留 %d 天）：%v", days, err)
			break
		}
		affected += n
		if n < int64(batchSize) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if affected <= 0 {
		return 0
	}
	// 载荷文件按日期目录整目录删，比逐条删快得多（与手动清理同口径）
	cutoffDay := a.Now().AddDate(0, 0, -days).Format("2006-01-02")
	purged := a.PayloadPurgeBefore(cutoffDay)
	log.Printf("请求日志自动过期：删除 %d 条（保留 %d 天），载荷文件 %d 个", affected, days, purged)
	return int(affected)
}

// PurgeExpiredBalanceLogs 删除超过保留期的余额流水，返回删除行数
//
// 注意：这只删 balance_logs（流水明细），**不动** users.balance /
// granted_balance 与 usage_daily —— 删明细不应影响账户余额与报表。
func (a *App) PurgeExpiredBalanceLogs() int {
	if a.DB == nil {
		return 0
	}
	days := a.BalanceLogRetainDays()
	cutoff := a.Now().AddDate(0, 0, -days).Format("2006-01-02 15:04:05")
	affected, _, err := a.DB.Exec("DELETE FROM balance_logs WHERE created_at < ?", cutoff)
	if err != nil {
		log.Printf("余额流水自动过期失败（保留 %d 天）：%v", days, err)
		return 0
	}
	if affected > 0 {
		log.Printf("余额流水自动过期：删除 %d 条（保留 %d 天）", affected, days)
	}
	return int(affected)
}

// logPurgeMarkKey 每日清理的幂等标记键
const logPurgeMarkKey = "purge:logs"

// moderationPurgeMarkKey 违规留证每日清理的幂等标记键
const moderationPurgeMarkKey = "purge:moderation"

// maybePurgeModeration 每日一次清理过期违规留证
//
// 与 maybePurgeExpiredLogs 同一套幂等思路：Redis 日期标记控制频率，
// 标记写在**成功之后**——删除失败时当天还要能重试。
func (s *Scheduler) maybePurgeModeration() {
	today := s.app.Now().Format("2006-01-02")
	if v, err := s.app.Redis.Get(moderationPurgeMarkKey); err == nil && v == today {
		return // 今天已清理过
	}
	n := s.app.PurgeExpiredModeration()
	s.app.Redis.SetEX(moderationPurgeMarkKey, 25*3600, today)
	if n > 0 {
		log.Printf("违规留证过期清理完成：删除 %d 个文件", n)
	}
}

// maybePurgeExpiredLogs 每日一次清理过期日志
//
// 与 maybePurgeRateCounters 同一套幂等思路：用 Redis 日期标记控制频率，
// 天然每天一次、可重入；Redis 不可用时下次 tick 会重试，不会漏掉。
//
// 为什么把标记写在**成功后**：DELETE 失败（如锁等待超时）时若已写标记，
// 当天就不会再尝试，过期数据要再积压一天。宁可多试几次。
func (s *Scheduler) maybePurgeExpiredLogs() {
	today := s.app.Now().Format("2006-01-02")
	if v, err := s.app.Redis.Get(logPurgeMarkKey); err == nil && v == today {
		return // 今天已清理过
	}
	reqN := s.app.PurgeExpiredRequestLogs()
	balN := s.app.PurgeExpiredBalanceLogs()
	s.app.Redis.SetEX(logPurgeMarkKey, 25*3600, today)
	if reqN > 0 || balN > 0 {
		log.Printf("日志过期清理完成：请求日志 %d 条 / 余额流水 %d 条", reqN, balN)
	}
}
