// 阶段 8 T8.7：并发量采样（进程内全局活跃数 → metrics_minute 空维度汇总行）。
//
// 采样每 10s 一次，写入当分钟行的 max_concurrency/avg_concurrency；
// 维度键为空串/0，与 rollup 的非空维度行互不覆盖（见 metrics_rollup.go）。
package app

import (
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
