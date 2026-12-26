// 几个不属于任何专项文件的调度任务实现（为压 scheduler.go 行数拆出）。
//
// 纯迁移，逻辑逐字不变：maybePurgeRateCounters / maybeProbeFields / maybeMihomo。
// 它们原先在 scheduler.go 尾部，与池化机制拆开后 scheduler.go 回到目标线内。
package app

import (
	"log"
)

// maybePurgeRateCounters 每日一次清理过期限流计数
//
// 用 Redis 的日期标记控制频率：每轮 tick 都跑 DELETE 是浪费
// （大多数时候删不到行），而日期标记让它天然每天一次、幂等、可重入。
// 标记 25 小时过期，跨天自动失效，不需要额外清理。
func (s *workerTasks) maybePurgeRateCounters() {
	const markKey = "purge:rate_counters"
	today := s.app.Now().Format("2006-01-02")
	if v, err := s.app.Redis.Get(markKey); err == nil && v == today {
		return // 今天已清理过
	}
	n := s.app.PurgeOldRateCounters(30)
	// 成功才写标记：Redis 不可用时下次 tick 会重试，不会漏掉清理
	s.app.Redis.SetEX(markKey, 25*3600, today)
	if n > 0 {
		log.Printf("限流计数清理：删除 %d 行 30 天前的记录", n)
	}
}

// maybeProbeFields 补探「还没有能力记录」的源
//
// 为什么放在调度里：新加源已由保存时异步探测覆盖，但仍有漏网场景——
// 缓存过期（24h）、探测当时因限流失败、或源是直接改库/导入进来的。
// 每轮最多探 1 个源且带退避，不会把上游打到限流。
func (s *workerTasks) maybeProbeFields() {
	n := s.app.ProbeMissingSources()
	if n > 0 {
		log.Printf("字段能力补探：本轮探测 %d 个源", n)
	}
}

// maybeMihomo mihomo 进程保活 + 标记文件处理
//
// 为什么可以内置而不必再用 cron：Go 进程本身就是常驻的，
// 用 ticker 每轮检查比 cron 更精确，且不需要外部脚本。
func (s *workerTasks) maybeMihomo() {
	s.app.MihomoKeepAlive()
}
