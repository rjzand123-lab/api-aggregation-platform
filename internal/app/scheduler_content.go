// 调度器：内容缓存补删（从 scheduler.go 按职责拆出）。
//
// 拆出来是因为 scheduler.go 加到 210 行超目标线，而这个方法与
// 「日汇总落库 / 限流清理 / 保活」等既有任务没有关系，
// 它只服务内容缓存这一件事（见 contentinvalidate_retry.go）。
package app

// maybeRetryContentInvalidate 补删内容缓存失效失败的键
//
// 内容缓存不设过期时间（见 contentblock.go 的语义说明），正确性完全
// 押在「修改时那次 DEL 成功」上。Redis 抖动或熔断时 DEL 会失败，
// 这些键被登记在 contentRetry 里，由这里每分钟补一次。
//
// 正常情况下待补删表为空，这一步只是读一个 len()，零开销。
func (s *workerTasks) maybeRetryContentInvalidate() {
	if s.app.ContentInvalidatePendingCount() > 0 {
		s.app.ContentRetryInvalidations()
	}
	// 公告缓存同理：永久缓存删失败会让旧公告永远不消失
	if s.app.AnnouncementInvalidatePendingCount() > 0 {
		s.app.AnnouncementRetryInvalidations()
	}
	// model_meta 同理：删失败会让模型能力/上下文长度一直是旧值
	if s.app.ModelMetaInvalidatePendingCount() > 0 {
		s.app.ModelMetaRetryInvalidations()
	}
}
