// 阶段 8 T8.7：并发量采样（进程内全局活跃数 → metrics_minute 空维度汇总行）。
//
// 采样每 10s 一次，写入当分钟行的 max_concurrency/avg_concurrency；
// 维度键为空串/0，与 rollup 的非空维度行互不覆盖（见 metrics_rollup.go）。
package app

import (
	"log"
	"sync"
	"time"
)

// metricsConcurrencySampleInterval 并发采样间隔（§4.4：每 10s 采样）
const metricsConcurrencySampleInterval = 10 * time.Second

// ConcurrencySnapshot 当前本实例在飞请求总数（全进程所有 Key 之和）。
func ConcurrencySnapshot() int {
	return int(globalConcActive.Load())
}

// concurrencyMinuteAccumulator 当分钟并发采样的最大值/均值累加器。
type concurrencyMinuteAccumulator struct {
	Minute string
	Max    int
	Sum    int64
	N      int64
}

// Observe 记录一次采样；跨分钟自动清零。
func (c *concurrencyMinuteAccumulator) Observe(now time.Time, v int) {
	minute := now.Format("2006-01-02 15:04:00")
	if c.Minute != minute {
		c.Minute = minute
		c.Max = 0
		c.Sum = 0
		c.N = 0
	}
	if v < 0 {
		v = 0
	}
	if v > c.Max {
		c.Max = v
	}
	c.Sum += int64(v)
	c.N++
}

// Avg 当分钟采样均值。
func (c *concurrencyMinuteAccumulator) Avg() float64 {
	if c.N <= 0 {
		return 0
	}
	return float64(c.Sum) / float64(c.N)
}

// writeConcurrencySample 写入空维度汇总行（唯一键冲突时取较大峰值、覆盖均值）。
func (a *App) writeConcurrencySample(acc *concurrencyMinuteAccumulator) error {
	if a == nil || a.DB == nil || acc == nil || acc.Minute == "" {
		return nil
	}
	avg := roundTo(acc.Avg(), 2)
	_, _, err := a.DB.Exec(
		`INSERT INTO metrics_minute
		 (minute, model, source_id, source_key_id, user_id, protocol,
		  max_concurrency, avg_concurrency)
		 VALUES (?, '', 0, 0, 0, '', ?, ?)
		 ON DUPLICATE KEY UPDATE
		  max_concurrency = GREATEST(max_concurrency, VALUES(max_concurrency)),
		  avg_concurrency = VALUES(avg_concurrency)`,
		acc.Minute, acc.Max, avg)
	return err
}

// 采样 goroutine 的启动登记（避免改 Scheduler 结构体；每实例只启动一次）
var (
	metricsSamplerMu      sync.Mutex
	metricsSamplerStarted = map[*Scheduler]bool{}
)

// ensureMetricsConcurrencySampler 惰性启动每实例唯一的并发采样 goroutine。
func (s *Scheduler) ensureMetricsConcurrencySampler() {
	if s == nil || s.stop == nil {
		return
	}
	metricsSamplerMu.Lock()
	if metricsSamplerStarted[s] {
		metricsSamplerMu.Unlock()
		return
	}
	metricsSamplerStarted[s] = true
	metricsSamplerMu.Unlock()
	go s.metricsConcurrencySamplerLoop()
}

// metricsConcurrencySamplerLoop 每 10s 采样一次，受 metrics_rollup_enabled 控制。
func (s *Scheduler) metricsConcurrencySamplerLoop() {
	ticker := time.NewTicker(metricsConcurrencySampleInterval)
	defer ticker.Stop()
	var acc concurrencyMinuteAccumulator
	lastLogMinute := ""
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			if s.app == nil || s.app.DB == nil {
				continue
			}
			if s.app.SettingInt(metricsRollupEnabledKey, 0) != 1 {
				continue
			}
			now := s.app.Now()
			acc.Observe(now, ConcurrencySnapshot())
			if err := s.app.writeConcurrencySample(&acc); err != nil {
				if acc.Minute != lastLogMinute {
					lastLogMinute = acc.Minute
					log.Printf("[metrics] 并发采样写入失败（%s）：%v", acc.Minute, err)
				}
			}
		}
	}
}
