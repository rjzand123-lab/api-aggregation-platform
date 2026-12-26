// 调度器的用量落库任务（从 scheduler.go 按职责拆出）。
package app

import "log"

// maybeFlushUsage 把 Redis 里已完成的分钟桶刷入日汇总表
//
// 只在真的有桶时打日志，避免每分钟都刷一行无意义输出。
func (s *workerTasks) maybeFlushUsage() {
	buckets, rows := s.app.UsageDailyFlush()
	if buckets > 0 {
		log.Printf("[usage] 日汇总落库：%d 个分钟桶 / %d 行", buckets, rows)
	}
}
