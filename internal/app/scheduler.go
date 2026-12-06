// 后台定时任务：mihomo 保活、coding-ref 每日抓取、反代账号积分刷新与签到。
//
// 全部由本服务的 ticker 驱动，**不依赖任何外部 cron 或 shell 脚本**
// （项目已无 PHP，原 proxy/keepalive.sh 与 scripts/relay-cron.php 均已移除）。
//
// 各项职责：
//   - mihomo 保活：处理 stop.flag / update.flag，未运行则拉起（见 mihomo.go）
//   - coding-ref 每日抓取：用 runtime/coding-ref.last 标记「今天是否已跑」，
//     保证同一进程重启后不会重复抓取
//   - 反代账号积分刷新 + 自动签到：见 relaycron.go 的 RelayCronRun
//
// 为什么用 ticker 而不是 cron：cron 需要额外的 flock 防重入，而锁文件 fd 会被
// 子进程继承，导致「锁永远拿不到、保活静默失效」（原 keepalive.sh 踩过这个坑，
// 靠 3>&- 关闭 fd 才修好）。进程内 ticker + TryLock 天然没有这类问题。
package app

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Scheduler 定时任务调度器
type Scheduler struct {
	app      *App
	stop     chan struct{}
	interval time.Duration
}

// NewScheduler 创建调度器（默认每分钟检查一次，与 cron 粒度一致）
func NewScheduler(a *App) *Scheduler {
	return &Scheduler{app: a, stop: make(chan struct{}), interval: time.Minute}
}

// Start 启动调度循环
func (s *Scheduler) Start() {
	go s.loop()
	log.Printf("定时任务已启动（每分钟检查，coding-ref 每日一次）")
}

// Stop 停止
func (s *Scheduler) Stop() {
	close(s.stop)
}

func (s *Scheduler) loop() {
	// 启动时先跑一次（若今天还没跑）
	s.tick()
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.tick()
		}
	}
}

func (s *Scheduler) tick() {
	// 内容缓存补删：ContentInvalidate 删失败时登记的键在这里补上。
	// 放在最前——它关系到「后台改完用户能不能看到新内容」，比其他维护更重要。
	s.maybeRetryContentInvalidate()

	// 日用量汇总落库：把「已走完的分钟桶」刷入 usage_daily（见 usagedaily.go）。
	// 放在最前：它是最轻的一步，且晚刷会让统计延迟到下一分钟才可见。
	s.maybeFlushUsage()
	// 额度包用尽口径：先把 settings 里的口径同步进判定层（每分钟一次，
	// 走 5s 缓存的 SettingGet），再把上一分钟累计的分歧计数落库。
	// 顺序不能反：先同步再落库，才能保证「计数归属的口径」与「当时生效的
	// 口径」是同一分钟的状态。
	s.app.syncPartExhaustPolicy()
	s.app.flushPartExhaustDivergence()
	s.maybePurgeRateCounters()
	// 日志过期清理（请求日志默认 7 天 / 余额流水默认 15 天，见 logretention.go）
	s.maybePurgeExpiredLogs()
	// mihomo 保活：替代 proxy/keepalive.sh（每分钟，与 cron 粒度一致）
	// 放在最前：它决定代理是否可用，反代调度依赖代理出网。
	s.maybeMihomo()
	s.maybeRelayCron()
	s.maybeRefreshWorkBuddy()
	s.maybeCodingRef()
	s.maybeProbeFields()
	s.maybeProbeInputBudget()
	s.maybePayExpire()
	// 发货崩溃恢复：补发「钱收了、货没发」的单（见 paydeliver_recover.go）。
	// 必须排在 maybePayExpire 之后：关单/查单先把订单状态推进到位，
	// 恢复只处理已经确认 PAID 的单，顺序反了会白扫一轮。
	s.maybeDeliverRecover()
	// 订单表历史清理：只删未支付，PAID 永不删（见 payorder_purge.go）。
	// 排在发货恢复之后：恢复依赖订单行存在，先清会让「待恢复的单」凭空消失。
	s.maybePurgePayOrders()
	s.maybeFreeDaily()
}

// maybePurgeRateCounters 每日一次清理过期限流计数
//
// 用 Redis 的日期标记控制频率：每轮 tick 都跑 DELETE 是浪费
// （大多数时候删不到行），而日期标记让它天然每天一次、幂等、可重入。
// 标记 25 小时过期，跨天自动失效，不需要额外清理。
func (s *Scheduler) maybePurgeRateCounters() {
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
func (s *Scheduler) maybeProbeFields() {
	n := s.app.ProbeMissingSources()
	if n > 0 {
		log.Printf("字段能力补探：本轮探测 %d 个源", n)
	}
}

// maybeMihomo mihomo 进程保活 + 标记文件处理
//
// 为什么可以内置而不必再用 cron：Go 进程本身就是常驻的，
// 用 ticker 每轮检查比 cron 更精确，且不需要外部脚本。
func (s *Scheduler) maybeMihomo() {
	s.app.MihomoKeepAlive()
}

// relayCronLockPath 反代账号调度的锁文件（与 PHP 侧同一路径，保证不重复执行）
func (s *Scheduler) relayCronLockPath() string {
	return filepath.Join(s.app.Cfg.RuntimeDir, "relay-cron.lock")
}

// maybeRelayCron 反代账号积分刷新 + 到点签到
//
// 用文件锁防止重入：上一轮未结束（网络慢）时本轮直接跳过，不排队堆积。
// 与 PHP scripts/relay-cron.php 的 flock(LOCK_EX|LOCK_NB) 行为一致。
func (s *Scheduler) maybeRelayCron() {
	lock, err := os.OpenFile(s.relayCronLockPath(),
		os.O_CREATE|os.O_RDWR, 0644)
	if err != nil {
		log.Printf("反代调度：无法创建锁文件: %v", err)
		return
	}
	defer lock.Close()

	if !lockFileNonBlocking(lock) {
		return // 上一轮还在跑，跳过
	}
	sum := s.app.RelayCronRun()
	log.Printf("反代调度完成：账号 %d，积分 %d(失败%d)，签到 %d(失败%d)",
		sum.Accounts, sum.Credits, sum.CreditsFailed, sum.Checkin, sum.CheckinFailed)
}

// lockFileNonBlocking 尝试获取非阻塞文件锁
//
// 用 flock 系统调用。锁被持有时返回 false（对齐 PHP 的 flock(LOCK_EX|LOCK_NB)）。
func lockFileNonBlocking(f *os.File) bool {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return true
	}
	// EWOULDBLOCK / EAGAIN = 锁已被持有
	if err == syscall.EWOULDBLOCK || err == syscall.EAGAIN {
		return false
	}
	// 其他错误（如 fd 问题）也视为获取失败，跳过本轮
	return false
}

// codingRefMarkPath 标记文件路径（与 PHP 侧同一路径，保证两侧互斥）
func (s *Scheduler) codingRefMarkPath() string {
	return filepath.Join(s.app.Cfg.RuntimeDir, "coding-ref.last")
}

// maybeCodingRef 每日一次编程参考抓取
//
// 频率用日期标记自控，不新增定时任务：标记文件记录「上次抓取日期」，
// 非今天才执行 → 天然每日一次、幂等、可重入。与 PHP keepalive.sh 完全一致。
func (s *Scheduler) maybeCodingRef() {
	today := s.app.Now().Format("2006-01-02")
	if b, err := os.ReadFile(s.codingRefMarkPath()); err == nil {
		if strings.TrimSpace(string(b)) == today {
			return // 今天已跑过（可能是 PHP 侧跑的，不能重复）
		}
	}

	res, err := s.app.RunCodingRefUpdate()
	if err != nil {
		log.Printf("coding-ref 抓取失败: %v", err)
		return // 失败不写标记，下次 tick 重试
	}
	// 成功才写标记
	if werr := os.WriteFile(s.codingRefMarkPath(), []byte(today+"\n"), 0644); werr != nil {
		log.Printf("coding-ref 标记写入失败: %v", werr)
	}
	log.Printf("coding-ref 完成：目录 %d 个模型，待标注 %d，命中 %d，更新 %d，跳过 %d",
		res.CatalogSize, res.Targets, res.Matched, res.Changed, res.Skipped)
}
