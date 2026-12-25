// 后台定时任务：mihomo 保活、coding-ref 每日抓取、反代账号积分刷新与签到。
//
// 全部由本服务的 ticker 驱动，**不依赖任何外部 cron 或 shell 脚本**
// （项目已无 PHP，原 proxy/keepalive.sh 与 scripts/relay-cron.php 均已移除）。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"log"
	"time"
)

// Scheduler 定时任务调度器
//
// 两池设计（审查 07 🟡13）：原实现把全部维护任务串在**一条** goroutine 上，
// 任一慢任务（relay cron / probe / 日志清理，均做网络或大表 IO）都会把这轮
// 详细决策记录已移入知识库与提交说明。
type Scheduler struct {
	app      *App
	stop     chan struct{}
	interval time.Duration
	// orderInterval 订单池独立节奏：比巡检更密，确保关单/补发货及时
	orderInterval time.Duration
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
