// 后台定时任务的「两池」执行机制：订单池 / 巡检池（审查 07 🟡13）。
//
// 从 scheduler.go 按职责拆出（原文件近 240 行死线）：那边只放调度器结构、
// 启停与各 maybe* 任务实现；这里只放「把任务注册表跑起来」的池化逻辑。
// 任务注册表（orderTasks / patrolTasks）仍在本文件单点定义，新增任务只改这里。
package app

import (
	"log"
	"sync"
	"time"
)

// patrolHeavyConcurrency 巡检池中「重任务」的并发上限
const patrolHeavyConcurrency = 3

// schedTask 一条调度任务（注册表的单点定义单元）
type schedTask struct {
	name    string
	run     func()
	heavy   bool // true = 可能做网络/大表 IO，放独立 goroutine + 防重入
	ownLock bool // true = 任务内部自带分布式锁，池层不再重复加锁
}

// loopOrders 订单池：30s 一跳，只跑影响钱的关单/补发货/订单清理。
func (s *Scheduler) loopOrders() {
	s.tickOrders()
	ticker := time.NewTicker(s.orderInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.tickOrders()
		}
	}
}

// loopPatrol 巡检池：1 分钟一跳。
func (s *Scheduler) loopPatrol() {
	s.tickPatrol()
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.tickPatrol()
		}
	}
}

// orderTasks 订单池任务注册表（单点定义）
func (s *Scheduler) orderTasks() []schedTask {
	return []schedTask{
		{name: "pay_expire", run: s.maybePayExpire},
		// 发货崩溃恢复：补发「钱收了、货没发」的单（见 paydeliver_recover.go）。
		// 必须排在 maybePayExpire 之后：关单/查单先把订单状态推进到位，
		// 恢复只处理已经确认 PAID 的单，顺序反了会白扫一轮。
		{name: "deliver_recover", run: s.maybeDeliverRecover},
		// 订单表历史清理：只删未支付，PAID 永不删（见 payorder_purge.go）。
		// 排在发货恢复之后：恢复依赖订单行存在，先清会让「待恢复的单」凭空消失。
		{name: "purge_pay_orders", run: s.maybePurgePayOrders},
	}
}

// patrolTasks 巡检池任务注册表（单点定义）
//
// heavy=true 的任务可能做网络/大表 IO：各自起 goroutine + 分布式锁防重入，
// 慢任务不阻塞同一池里的轻量任务与下一轮 tick。
func (s *Scheduler) patrolTasks() []schedTask {
	return []schedTask{
		// 内容缓存补删：ContentInvalidate 删失败时登记的键在这里补上。
		// 放最前——关系到「后台改完用户能不能看到新内容」，比其他维护更重要。
		{name: "retry_content_invalidate", run: s.maybeRetryContentInvalidate},
		// 日用量汇总落库：把「已走完的分钟桶」刷入 usage_daily（见 usagedaily.go）。
		// 放最前：最轻的一步，晚刷会让统计延迟到下一分钟才可见。
		{name: "flush_usage", run: s.maybeFlushUsage},
		// 额度包用尽口径：先同步 settings 口径进判定层，再落库分歧计数。
		// 顺序不能反：先同步再落库，计数归属口径才与当时生效口径同一分钟。
		{name: "part_exhaust_sync", run: func() {
			s.app.syncPartExhaustPolicy()
			s.app.flushPartExhaustDivergence()
		}},
		{name: "purge_rate_counters", run: s.maybePurgeRateCounters},
		// 卡死的「进行中」日志行兜底（见 logging_pending_sweep.go）：
		// 进程中途退出/客户端断开会让占位行永远停在 status=2。
		// 轻量（一条带索引的 UPDATE），放在巡检池。
		{name: "sweep_pending_logs", run: func() { s.app.SweepStalePendingLogs() }},
		// 日志过期清理（默认 7/15 天，见 logretention.go）：可能删几十万行，标 heavy。
		{name: "purge_expired_logs", run: s.maybePurgeExpiredLogs, heavy: true},
		// 违规留证过期清理（默认 15 天 = 用户端申诉期，见 moderation_retention.go）。
		// 与日志清理分开：一个是排障数据，一个是争议证据，生命周期由不同规则决定。
		{name: "purge_moderation", run: s.maybePurgeModeration, heavy: true},
		// mihomo 保活：替代 proxy/keepalive.sh；决定代理是否可用，反代依赖它出网。
		{name: "mihomo", run: s.maybeMihomo, heavy: true},
		{name: "relay_cron", run: s.maybeRelayCron, heavy: true},
		{name: "refresh_workbuddy", run: s.maybeRefreshWorkBuddy, heavy: true},
		{name: "coding_ref", run: s.maybeCodingRef, heavy: true},
		{name: "health_check", run: s.maybeHealthCheck, heavy: true, ownLock: true},
		{name: "probe_fields", run: s.maybeProbeFields, heavy: true},
		{name: "probe_input_budget", run: s.maybeProbeInputBudget, heavy: true},
		// 换算系数自动校准（2026-12-09）：从历史日志算各源真实的「字符/token」，
		// 与 probe_input_budget 是同一件事的两半——那个管「模型能吃多少 token」，
		// 这个管「字符怎么折成 token」。量尺歪了，容量算得再准也没用。
		// 轻量（一次 GROUP BY），不放 heavy。
		{name: "calibrate_ratio", run: s.maybeCalibrateRatio},
		{name: "free_daily", run: s.maybeFreeDaily},
		// 阶段 6 账本 Worker：过期 hold 恢复 + 每日对账（billing_v2=1 时生效，
		// 见 billingv2_worker.go）。轻量扫描，放巡检池。
		{name: "billing_v2_worker", run: s.maybeBillingV2Worker},
		// 阶段 8：指标聚合与并发采样（settings metrics_rollup_enabled 控制，默认关）。
		{name: "metrics_rollup", run: s.maybeMetricsRollup},
		// 阶段 8：日志归档（settings log_archive_enabled 控制，默认关，重 IO）。
		{name: "log_archive", run: s.maybeArchiveLogs, heavy: true},
		// 阶段 8：告警规则评估（settings alert_eval_enabled 控制，默认关）。
		{name: "alert_eval", run: s.maybeAlertEval},
	}
}

// tickOrders 订单池一轮
func (s *Scheduler) tickOrders() {
	for _, t := range s.orderTasks() {
		s.safeRun(t)
	}
}

// tickPatrol 巡检池一轮：轻量任务同步串行，重任务各自并发（限 patrolHeavyConcurrency）。
func (s *Scheduler) tickPatrol() {
	sem := make(chan struct{}, patrolHeavyConcurrency)
	var wg sync.WaitGroup
	for _, t := range s.patrolTasks() {
		if !t.heavy {
			s.safeRun(t)
			continue
		}
		wg.Add(1)
		go func(t schedTask) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			s.safeRun(t)
		}(t)
	}
	wg.Wait()
}

// safeRun 跑一条任务：重任务用分布式锁 lock:<任务名> 防重入（Redis 不可用时
// 退化进程内互斥），panic 兜底不影响其它任务。
func (s *Scheduler) safeRun(t schedTask) {
	if t.heavy && !t.ownLock {
		token, ok := s.app.DistLockAcquire(t.name, distLockHeavyTTL)
		if !ok {
			return // 上一轮同名重任务还在跑或被其它实例持有：跳过本轮
		}
		defer s.app.DistLockRelease(t.name, token)
		defer s.app.keepDistLock(t.name, token, distLockHeavyTTL)()
	}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("定时任务 %s panic: %v", t.name, r)
		}
	}()
	t.run()
}
