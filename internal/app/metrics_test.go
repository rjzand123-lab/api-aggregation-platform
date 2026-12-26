// 阶段 8 T8.5/T8.6/T8.11：直方图、分位数、ttft 过滤与聚合纯函数测试。
package app

import (
	"math"
	"testing"
)

// TestHistogramBucketBoundaries 桶边界：<=上界落入该桶，超 60s 落 +Inf。
func TestHistogramBucketBoundaries(t *testing.T) {
	h := NewHistogram()
	// 边界值：0,10→桶0；11,50→桶1；51,100→桶2；60000→桶10；60001→+Inf 桶11
	for _, v := range []int64{0, 10, 11, 50, 51, 100, 60000, 60001} {
		h.Add(v)
	}
	want := map[int]int64{0: 2, 1: 2, 2: 2, 10: 1, 11: 1}
	if h.Total() != 8 {
		t.Fatalf("样本总数应为 8，实际 %d", h.Total())
	}
	for idx, n := range want {
		if h.Counts[idx] != n {
			t.Fatalf("桶 %d 计数应为 %d，实际 %d", idx, n, h.Counts[idx])
		}
	}
	// 负数按 0 处理
	h2 := NewHistogram()
	h2.Add(-5)
	if h2.Counts[0] != 1 {
		t.Fatalf("负延迟应按 0 落入首桶，实际桶0=%d", h2.Counts[0])
	}
}

// TestHistogramJSONRoundTrip 直方图 JSON 编解码往返一致。
func TestHistogramJSONRoundTrip(t *testing.T) {
	h := NewHistogram()
	h.Add(5)
	h.Add(300)
	h.Add(99999)
	s := MarshalHistogram(h)
	got := UnmarshalHistogram(s)
	if got.Total() != 3 || got.Counts[0] != 1 || got.Counts[4] != 1 || got.Counts[len(got.Bounds)] != 1 {
		t.Fatalf("往返后直方图不一致: %+v", got)
	}
	if empty := UnmarshalHistogram(""); empty.Total() != 0 {
		t.Fatalf("空串应得到空直方图，实际 total=%d", empty.Total())
	}
	if bad := UnmarshalHistogram("{bad"); bad.Total() != 0 {
		t.Fatalf("非法 JSON 应得到空直方图，实际 total=%d", bad.Total())
	}
}

// TestHistogramMerge 合并两份直方图后总数为两者之和。
func TestHistogramMerge(t *testing.T) {
	a := NewHistogram()
	a.Add(20)
	a.Add(80)
	b := NewHistogram()
	b.Add(20)
	b.Add(800)
	a.Merge(b)
	if a.Total() != 4 {
		t.Fatalf("合并后总数应为 4，实际 %d", a.Total())
	}
	if a.Counts[1] != 2 || a.Counts[2] != 1 || a.Counts[5] != 1 {
		t.Fatalf("合并后桶计数不符: %+v", a.Counts)
	}
}

// TestPercentileEmpty 空直方图返回 0，非法 p 不 panic。
func TestPercentileEmpty(t *testing.T) {
	h := NewHistogram()
	for _, p := range []float64{0, 50, 95, 99, 100, -1, 120} {
		if got := Percentile(h, p); got != 0 {
			t.Fatalf("空直方图 p=%v 应返回 0，实际 %v", p, got)
		}
	}
}

// TestPercentileAccuracy 1..100 均匀样本：P50/P95/P99 误差在桶宽内。
func TestPercentileAccuracy(t *testing.T) {
	h := NewHistogram()
	for v := int64(1); v <= 100; v++ {
		h.Add(v)
	}
	cases := []struct {
		p    float64
		want float64
	}{
		{50, 50}, {95, 95}, {99, 99},
	}
	for _, c := range cases {
		got := Percentile(h, c.p)
		if math.Abs(got-c.want) > 1 {
			t.Fatalf("P%v 估算 %.2f 偏离期望 %.2f 超过 1ms", c.p, got, c.want)
		}
	}
	// 单调性：P50 <= P95 <= P99
	p50, p95, p99 := Percentile(h, 50), Percentile(h, 95), Percentile(h, 99)
	if !(p50 <= p95 && p95 <= p99) {
		t.Fatalf("分位应单调递增: p50=%v p95=%v p99=%v", p50, p95, p99)
	}
}

// TestPercentileInfBucket 全落 +Inf 桶时返回最后一个有界上界（保守估计）。
func TestPercentileInfBucket(t *testing.T) {
	h := NewHistogram()
	for i := 0; i < 10; i++ {
		h.Add(120000)
	}
	if got := Percentile(h, 99); got != 60000 {
		t.Fatalf("+Inf 桶 P99 应保守返回 60000，实际 %v", got)
	}
}

// TestMetricAggTTFTFilter ttft 只统计 >0（非流式 -1 不参与）；延迟只统计 >0。
func TestMetricAggTTFTFilter(t *testing.T) {
	agg := &MetricAgg{Histogram: NewHistogram()}
	agg.Add(MetricRecord{Success: true, LatencyMS: 200, TTFTMS: 80, PromptTokens: 10, CompletionTokens: 5, CachedTokens: 2, Cost: 0.5})
	agg.Add(MetricRecord{Success: true, LatencyMS: 300, TTFTMS: -1, PromptTokens: 20, CompletionTokens: 6})
	agg.Add(MetricRecord{Success: false, LatencyMS: 0, TTFTMS: 0})

	if agg.Total != 3 || agg.OK != 2 || agg.Fail != 1 {
		t.Fatalf("次数统计不符: %+v", agg)
	}
	if agg.TTFTCount != 1 || agg.TTFTSumMS != 80 {
		t.Fatalf("ttft 只应计 1 次 80ms，实际 count=%d sum=%d", agg.TTFTCount, agg.TTFTSumMS)
	}
	if agg.LatencySumMS != 500 || agg.Histogram.Total() != 2 {
		t.Fatalf("延迟只应计 200+300，实际 sum=%d histTotal=%d", agg.LatencySumMS, agg.Histogram.Total())
	}
	if agg.PromptTokens != 30 || agg.CompletionTokens != 11 || agg.CachedTokens != 2 {
		t.Fatalf("token 累加不符: %+v", agg)
	}
	if math.Abs(agg.Cost-0.5) > 1e-9 {
		t.Fatalf("成本累加应为 0.5，实际 %v", agg.Cost)
	}
}

// TestMetricAggMerge 聚合合并：计数/直方图/最大并发累加，平均并发由调用方处理。
func TestMetricAggMerge(t *testing.T) {
	a := &MetricAgg{Histogram: NewHistogram()}
	a.Add(MetricRecord{Success: true, LatencyMS: 100, TTFTMS: 10})
	a.MaxConcurrency = 3
	b := &MetricAgg{Histogram: NewHistogram()}
	b.Add(MetricRecord{Success: false, LatencyMS: 50, TTFTMS: -1})
	b.MaxConcurrency = 7
	a.Merge(b)
	if a.Total != 2 || a.OK != 1 || a.Fail != 1 || a.LatencySumMS != 150 || a.TTFTCount != 1 {
		t.Fatalf("合并后计数不符: %+v", a)
	}
	if a.MaxConcurrency != 7 {
		t.Fatalf("最大并发应取 7，实际 %d", a.MaxConcurrency)
	}
	if a.Histogram.Total() != 2 {
		t.Fatalf("合并后直方图总数应为 2，实际 %d", a.Histogram.Total())
	}
}
