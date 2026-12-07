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
// relay cron 与 coding-ref 的锁文件/日期标记实现拆在同目录 scheduler_relay.go：
// 它们与「本进程内的维护任务」不是一类，而是与外部进程（原 PHP 侧）争同一份
// 文件资源的协调逻辑，改一处就该两处一起想。
//
// 为什么用 ticker 而不是 cron：cron 需要额外的 flock 防重入，而锁文件 fd 会被
// 子进程继承，导致「锁永远拿不到、保活静默失效」（原 keepalive.sh 踩过这个坑，
// 靠 3>&- 关闭 fd 才修好）。进程内 ticker + TryLock 天然没有这类问题。
package app

import (
	"log"
	"sync"
	"time"
)

// Scheduler 定时任务调度器
//
// 两池设计（审查 07 🟡13）：原实现把全部维护任务串在**一条** goroutine 上，
// 任一慢任务（relay cron / probe / 日志清理，均做网络或大表 IO）都会把这轮
// tick 里排在后面的关单/补发货一起推迟，直接影响钱。现在拆成两池：
//   - 订单池：pay expire / deliver recover / 订单清理，独立 30s ticker，
//     保证不被巡检类拖住；
//   - 巡检池：其余维护任务，1 分钟 ticker。轻量任务同步串行跑，重/网络
//     任务各自起 goroutine 并用 atomic.Bool 防重入，慢任务不再阻塞后续 tick。
//
// 各池独立并发上限（订单池 1、巡检池 heavy 上限 patrolHeavyConcurrency，
// 后者的定义与注册表在 scheduler_pool.go）。
type Scheduler struct {
	app      *App
	stop     chan struct{}
	interval time.Duration
	// orderInterval 订单池独立节奏：比巡检更密，确保关单/补发货及时
	orderInterval time.Duration
	// heavy 防重入标记：key=任务名，保证同名重任务不叠跑
	heavy sync.Map // map[string]*atomic.Bool
}

// NewScheduler 创建调度器（巡检 1 分钟 / 订单 30 秒）
func NewScheduler(a *App) *Scheduler {
	return &Scheduler{
		app:           a,
		stop:          make(chan struct{}),
		interval:      time.Minute,
		orderInterval: 30 * time.Second,
	}
}

// Start 启动调度循环（订单池 + 巡检池各一条 goroutine）
func (s *Scheduler) Start() {
	go s.loopOrders()
	go s.loopPatrol()
	log.Printf("定时任务已启动（巡检每 %s、订单每 %s，coding-ref 每日一次）", s.interval, s.orderInterval)
}

// Stop 停止
func (s *Scheduler) Stop() {
	close(s.stop)
}
