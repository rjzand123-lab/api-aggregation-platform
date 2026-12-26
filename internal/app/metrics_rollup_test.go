// 阶段 8 T8.5/T8.7：指标 rollup 纯函数与并发采样测试（不依赖 DB）。
package app

import (
	"math"
	"testing"
	"time"
)

// TestRollupCompleteMinuteWindow 窗口为最近 5 个完整分钟 [to-5m, to)。
func TestRollupCompleteMinuteWindow(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 34, 56, 789, time.UTC)
	from, to := completeMinuteWindow(now, 5)
	if !to.Equal(time.Date(2026, 12, 26, 12, 34, 0, 0, time.UTC)) {
		t.Fatalf("to 应为 12:34:00，实际 %v", to)
	}
	if !from.Equal(time.Date(2026, 12, 26, 12, 29, 0, 0, time.UTC)) {
		t.Fatalf("from 应为 12:29:00，实际 %v", from)
	}
	if got := to.Sub(from); got != 5*time.Minute {
		t.Fatalf("窗口长度应为 5 分钟，实际 %v", got)
	}
}

// TestRollupAggregateMinuteRows 按维度分组、ttft=-1 过滤、迟到时间截断到分钟。
func TestRollupAggregateMinuteRows(t *testing.T) {
	rows := []metricLogRow{
		{CreatedAt: "2026-12-26 12:30:01", Success: true, LatencyMS: 200, TTFTMS: 50,
			PromptTokens: 10, CompletionTokens: 4, CachedTokens: 1, Cost: 0.1,
			Model: "gpt-4o", SourceID: 2, SourceKeyID: 7, UserID: 3, Protocol: "openai"},
		{CreatedAt: "2026-12-26 12:30:45", Success: true, LatencyMS: 400, TTFTMS: -1,
			PromptTokens: 20, CompletionTokens: 6, Model: "gpt-4o", SourceID: 2,
			SourceKeyID: 7, UserID: 3, Protocol: "openai"},
		{CreatedAt: "2026-12-26T12:30:59", Success: false, LatencyMS: 0, TTFTMS: 0,
			Model: "gpt-4o", SourceID: 2, SourceKeyID: 7, UserID: 3, Protocol: "openai"},
		{CreatedAt: "bad-time", Success: true, Model: "x"},
	}
	aggs := aggregateMinuteRows(rows)
	key := MetricKey{Minute: "2026-12-26 12:30:00", Model: "gpt-4o",
		SourceID: 2, SourceKeyID: 7, UserID: 3, Protocol: "openai"}
	agg := aggs[key]
	if agg == nil {
		t.Fatalf("缺少预期维度键 %+v，实际 %v", key, aggs)
	}
	if agg.Total != 3 || agg.OK != 2 || agg.Fail != 1 {
		t.Fatalf("计数不符: total=%d ok=%d fail=%d", agg.Total, agg.OK, agg.Fail)
	}
	if agg.LatencySumMS != 600 || agg.Histogram.Total() != 2 {
		t.Fatalf("延迟口径不符: sum=%d hist=%d", agg.LatencySumMS, agg.Histogram.Total())
	}
	if agg.TTFTCount != 1 || agg.TTFTSumMS != 50 {
		t.Fatalf("ttft=-1 不应参与: count=%d sum=%d", agg.TTFTCount, agg.TTFTSumMS)
	}
	if agg.PromptTokens != 30 || agg.CompletionTokens != 10 || agg.CachedTokens != 1 {
		t.Fatalf("token 不符: %+v", agg)
	}
	if math.Abs(agg.Cost-0.1) > 1e-9 {
		t.Fatalf("成本应为 0.1，实际 %v", agg.Cost)
	}
	if len(aggs) != 1 {
		t.Fatalf("非法时间行应被跳过，实际分组数 %d", len(aggs))
	}
}

// TestRollupHourDayBucket 分钟键到小时/日桶的截断。
func TestRollupHourDayBucket(t *testing.T) {
	m := "2026-12-26 12:34:00"
	if got := metricHourBucket(m); got != "2026-12-26 12:00:00" {
		t.Fatalf("小时桶不符: %s", got)
	}
	if got := metricDayBucket(m); got != "2026-12-26" {
		t.Fatalf("日桶不符: %s", got)
	}
	if metricHourBucket("bad") != "" || metricDayBucket("bad") != "" {
		t.Fatal("非法分钟键应返回空桶")
	}
}

// TestRollupBucketMerge 小时汇总合并：直方图累加、并发峰值取最大、均值加权。
func TestRollupBucketMerge(t *testing.T) {
	h1 := NewHistogram()
	h1.Add(100)
	h2 := NewHistogram()
	h2.Add(2000)
	rows := []metricMinuteRow{
		{Minute: "2026-12-26 12:30:00", Model: "m", Total: 2, OK: 2, LatencySumMS: 100,
			TTFTSumMS: 30, TTFTCount: 1, PromptTokens: 5, Cost: 0.2,
			MaxConcurrency: 3, AvgConcurrency: 1.0, Histogram: MarshalHistogram(h1)},
		{Minute: "2026-12-26 12:31:00", Model: "m", Total: 6, OK: 5, Fail: 1, LatencySumMS: 2000,
			PromptTokens: 15, Cost: 0.8,
			MaxConcurrency: 9, AvgConcurrency: 5.0, Histogram: MarshalHistogram(h2)},
		{Minute: "2026-12-26 12:32:00", Model: "m", Total: 0, MaxConcurrency: 2, AvgConcurrency: 2.0},
	}
	buckets := aggregateMinuteRowsToBuckets(rows, metricHourBucket)
	if len(buckets) != 1 {
		t.Fatalf("应聚合为 1 个小时桶，实际 %d", len(buckets))
	}
	key := MetricKey{Minute: "2026-12-26 12:00:00", Model: "m"}
	b := buckets[key]
	if b == nil {
		t.Fatalf("缺少小时桶键 %+v", key)
	}
	if b.agg.Total != 8 || b.agg.OK != 7 || b.agg.Fail != 1 {
		t.Fatalf("小时计数不符: %+v", b.agg)
	}
	if b.agg.LatencySumMS != 2100 || b.agg.Histogram.Total() != 2 {
		t.Fatalf("小时延迟/直方图不符: sum=%d hist=%d", b.agg.LatencySumMS, b.agg.Histogram.Total())
	}
	if b.agg.MaxConcurrency != 9 {
		t.Fatalf("并发峰值应取 9，实际 %d", b.agg.MaxConcurrency)
	}
	// 加权：(2*1 + 6*5 + 1*2) / (2+6+1) = 34/9
	wantAvg := 34.0 / 9.0
	if math.Abs(b.avgConcurrency()-wantAvg) > 1e-9 {
		t.Fatalf("加权平均并发应为 %.4f，实际 %.4f", wantAvg, b.avgConcurrency())
	}
}

// TestRollupDisabledNoop 开关关闭 / 无 DB 时任务静默返回不 panic。
func TestRollupDisabledNoop(t *testing.T) {
	s := &workerTasks{app: &App{}}
	s.maybeMetricsRollup()
	(&workerTasks{}).maybeMetricsRollup()
	s2 := &workerTasks{app: newCtxTestApp(map[string]string{metricsRollupEnabledKey: "0"})}
	s2.maybeMetricsRollup()
}

// TestConcurrencyAccumulator 采样累加器：跨分钟清零、峰值与均值正确。
func TestConcurrencyAccumulator(t *testing.T) {
	var acc concurrencyMinuteAccumulator
	t0 := time.Date(2026, 12, 26, 12, 30, 1, 0, time.UTC)
	acc.Observe(t0, 2)
	acc.Observe(t0.Add(10*time.Second), 8)
	acc.Observe(t0.Add(20*time.Second), 5)
	if acc.Minute != "2026-12-26 12:30:00" || acc.Max != 8 {
		t.Fatalf("分钟/峰值不符: %+v", acc)
	}
	if math.Abs(acc.Avg()-5.0) > 1e-9 {
		t.Fatalf("均值应为 5.0，实际 %v", acc.Avg())
	}
	acc.Observe(t0.Add(70*time.Second), 1)
	if acc.Minute != "2026-12-26 12:31:00" || acc.Max != 1 || acc.N != 1 {
		t.Fatalf("跨分钟应清零重计: %+v", acc)
	}
	// 负数按 0
	acc.Observe(t0.Add(80*time.Second), -3)
	if acc.Max != 1 || acc.Sum != 1 || acc.N != 2 {
		t.Fatalf("负采样应按 0 处理: %+v", acc)
	}
}

// TestConcurrencySnapshot 全局活跃数随占用/释放变化，归零后快照为 0。
func TestConcurrencySnapshot(t *testing.T) {
	ResetConcurrency()
	defer ResetConcurrency()
	if got := ConcurrencySnapshot(); got != 0 {
		t.Fatalf("初始快照应为 0，实际 %d", got)
	}
	a := &App{}
	c := &Client{KeyID: 9101, Key: map[string]any{"max_concurrent": float64(2)}}
	r1, ok1 := a.Acquire(c)
	r2, ok2 := a.Acquire(c)
	if !ok1 || !ok2 {
		t.Fatalf("两次占用应成功")
	}
	if got := ConcurrencySnapshot(); got != 2 {
		t.Fatalf("占用后快照应为 2，实际 %d", got)
	}
	r1()
	r1() // 幂等释放不应多减
	if got := ConcurrencySnapshot(); got != 1 {
		t.Fatalf("释放一个后快照应为 1，实际 %d", got)
	}
	r2()
	if got := ConcurrencySnapshot(); got != 0 {
		t.Fatalf("全部释放后快照应为 0，实际 %d", got)
	}
	// 被拒绝的请求不改变快照
	rel, ok := a.AcquireKey(c, 1)
	if !ok {
		t.Fatalf("应能占用 1 个名额")
	}
	if _, ok2 := a.AcquireKey(c, 1); ok2 {
		t.Fatalf("上限 1 时第二次应被拒")
	}
	if got := ConcurrencySnapshot(); got != 1 {
		t.Fatalf("被拒请求不应计入快照，实际 %d", got)
	}
	rel()
	if got := ConcurrencySnapshot(); got != 0 {
		t.Fatalf("释放后应归零，实际 %d", got)
	}
}
