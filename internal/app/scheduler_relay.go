// 定时任务里「与外部进程协调」的那一半：反代账号 cron 与 coding-ref 每日抓取。
//
// ## 为什么单独成文件
//
// 本文件里每个函数都要跟「本进程之外的东西」对齐，而 scheduler.go 的其余部分
// 只在进程内跑：
//   - relayCronLockPath / lockFileNonBlocking / maybeRelayCron —— 与原 PHP
//     scripts/relay-cron.php 共用同一个 relay-cron.lock 与同一套
//     flock(LOCK_EX|LOCK_NB) 语义。锁文件路径或加锁方式一变，两侧就可能同时
//     跑同一批账号（重复签到、积分重复累加）。
//   - codingRefMarkPath / maybeCodingRef —— 与原 keepalive.sh 共用
//     runtime/coding-ref.last 里的日期，任一侧写过标记，另一侧当天就不能再跑。
//
// 路径常量与加锁方式必须成组阅读，所以它们不散落在核心 tick 循环里；
// 这里没有任何新逻辑，全部是从 scheduler.go 逐字搬来的原实现。
package app

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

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
