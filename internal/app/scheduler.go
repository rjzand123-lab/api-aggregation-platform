// 后台定时任务（替代 PHP 侧的 cron + keepalive.sh 调度职责）。
//
// 现状（切换前）：
//
//	php 由 www 用户 crontab 每分钟调用：
//	  proxy/keepalive.sh   → mihomo 保活 + 订阅更新 + 每日一次 coding-ref 抓取
//	  scripts/relay-cron.php → 反代账号签到/积分刷新调度
//
// 切换后：
//   - mihomo 保活**仍由 keepalive.sh 负责**（它要操作二进制进程，不适合放进 Web 服务）
//   - coding-ref 每日抓取改由本服务的 ticker 驱动，不再依赖 cron
//   - 反代账号积分刷新 + 自动签到改由本服务驱动，替代 scripts/relay-cron.php
//   - 判定「今天是否已跑」仍用 runtime/coding-ref.last 标记文件，
//     这样 PHP 与 Go 两套实现**不会重复抓取**，切换窗口内天然幂等
//
// 为什么不把 mihomo 保活也搬进来：那需要管理子进程生命周期（崩溃重启、日志轮转、
// fd 继承），而 keepalive.sh 已经踩平了这些坑（含 3>&- 关闭继承锁 fd 的事故）。
// Web 服务不该承担进程守护职责——职责边界清晰比「全都自己管」更可靠。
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
	// mihomo 保活：替代 proxy/keepalive.sh（每分钟，与 cron 粒度一致）
	// 放在最前：它决定代理是否可用，反代调度依赖代理出网。
	s.maybeMihomo()
	s.maybeRelayCron()
	s.maybeCodingRef()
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
