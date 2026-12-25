// 定时任务里「跨实例协调」的那一半：反代账号 cron 与 coding-ref 每日抓取。
//
// 防重入统一由巡检池的分布式锁（lock:<任务名>，见 scheduler_pool.go）承担；
// 本文件只负责编码「任务本体的执行频率」：coding-ref 用日期标记保证每日一次。
package app

import (
	"log"
	"os"
	"path/filepath"
	"strings"
)

// maybeRelayCron 反代账号积分刷新 + 到点签到
//
// 防重入由巡检池重任务锁 lock:relay_cron 承担；上一轮未结束（网络慢）时
// 本轮直接跳过，不排队堆积。
func (s *Scheduler) maybeRelayCron() {
	sum := s.app.RelayCronRun()
	log.Printf("反代调度完成：账号 %d，积分 %d(失败%d)，签到 %d(失败%d)",
		sum.Accounts, sum.Credits, sum.CreditsFailed, sum.Checkin, sum.CheckinFailed)
}

// codingRefMarkPath 标记文件路径（记录上次抓取日期，保证每日一次）
func (s *Scheduler) codingRefMarkPath() string {
	return filepath.Join(s.app.Cfg.RuntimeDir, "coding-ref.last")
}

// relayCronLockPath 反代账号调度的锁文件路径（保留给运维/回滚排查，不再加锁）
func (s *Scheduler) relayCronLockPath() string {
	return filepath.Join(s.app.Cfg.RuntimeDir, "relay-cron.lock")
}

// maybeCodingRef 每日一次编程参考抓取
//
// 频率用日期标记自控：标记文件记录「上次抓取日期」，非今天才执行 →
// 天然每日一次、幂等、可重入。跨实例防重入由 lock:coding_ref 承担。
func (s *Scheduler) maybeCodingRef() {
	today := s.app.Now().Format("2006-01-02")
	if b, err := os.ReadFile(s.codingRefMarkPath()); err == nil {
		if strings.TrimSpace(string(b)) == today {
			return // 今天已跑过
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
