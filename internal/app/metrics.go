// 阶段 8 T8.5/T8.6/T8.11：指标聚合的纯计算部分（直方图、分位数、维度聚合）。
//
// 不碰 DB/Redis，便于单测；落库与窗口调度在 metrics_rollup.go。
package app

import (
	"encoding/json"
	"math"
	"strings"
)

// defaultLatencyBounds 延迟直方图固定桶上界（毫秒）；最后一个桶是 +Inf。
var defaultLatencyBounds = []int64{10, 50, 100, 250, 500, 1000, 2000, 5000, 10000, 30000, 60000}

// Histogram 延迟直方图：Bounds 为上界数组，Counts 长度 = len(Bounds)+1（末位 +Inf）。
type Histogram struct {
	Bounds []int64 `json:"bounds"`
	Counts []int64 `json:"counts"`
}

// NewHistogram 新建空直方图（固定默认桶边界）。
func NewHistogram() Histogram {
	b := append([]int64(nil), defaultLatencyBounds...)
	return Histogram{Bounds: b, Counts: make([]int64, len(b)+1)}
}

// normalizedBounds 返回有效桶边界；空时回落默认。
func (h *Histogram) normalizedBounds() []int64 {
	if len(h.Bounds) == 0 {
		return defaultLatencyBounds
	}
	return h.Bounds
}

// normalize 把零值/长度不符的直方图整理成合法形状。
func (h *Histogram) normalize() {
	bounds := h.normalizedBounds()
	if len(h.Bounds) != len(bounds) {
		h.Bounds = append([]int64(nil), bounds...)
	}
	want := len(h.Bounds) + 1
	if len(h.Counts) != want {
		counts := make([]int64, want)
		copy(counts, h.Counts)
		h.Counts = counts
	}
}

// Add 记录一次延迟（毫秒）；ms<0 按 0 处理。
func (h *Histogram) Add(ms int64) {
	h.normalize()
	if ms < 0 {
		ms = 0
	}
	idx := len(h.Bounds) // 默认落 +Inf 桶
	for i, b := range h.Bounds {
		if ms <= b {
			idx = i
			break
		}
	}
	h.Counts[idx]++
}

// Merge 把另一份直方图按桶累加进来（桶边界不一致时按 h 的边界重分）。
func (h *Histogram) Merge(other Histogram) {
	if other.Total() == 0 {
		return
	}
	h.normalize()
	other.normalize()
	if len(other.Bounds) == len(h.Bounds) {
		same := true
		for i := range h.Bounds {
			if h.Bounds[i] != other.Bounds[i] {
				same = false
				break
			}
		}
		if same {
			for i := range h.Counts {
				h.Counts[i] += other.Counts[i]
			}
			return
		}
	}
	// 边界不同：用 other 每桶的代表值（上界或下界）重新落桶
	for i, c := range other.Counts {
		if c <= 0 {
			continue
		}
		rep := int64(0)
		if i < len(other.Bounds) {
			rep = other.Bounds[i]
		} else if len(other.Bounds) > 0 {
			rep = other.Bounds[len(other.Bounds)-1]
		}
		idx := len(h.Bounds)
		for j, b := range h.Bounds {
			if rep <= b {
				idx = j
				break
			}
		}
		h.Counts[idx] += c
	}
}

// Total 样本总数。
func (h Histogram) Total() int64 {
	var n int64
	for _, c := range h.Counts {
		n += c
	}
	return n
}

// MarshalHistogram 直方图编码为 JSON 文本（落 metrics_*.histogram）。
func MarshalHistogram(h Histogram) string {
	h.normalize()
	b, err := json.Marshal(h)
	if err != nil {
		return ""
	}
	return string(b)
}

// UnmarshalHistogram 解析直方图 JSON；空串/非法返回空直方图（不报错）。
func UnmarshalHistogram(s string) Histogram {
	h := NewHistogram()
	s = strings.TrimSpace(s)
	if s == "" {
		return h
	}
	var got Histogram
	if err := json.Unmarshal([]byte(s), &got); err != nil {
		return h
	}
	got.normalize()
	return got
}

// Percentile 按直方图近似分位（毫秒）；p 取 0-100，空直方图返回 0。
//
// 桶内按线性插值估算，误差不超过一个桶宽；+Inf 桶取最后一个有界桶上界作保守估计。
func Percentile(h Histogram, p float64) float64 {
	h.normalize()
	total := h.Total()
	if total <= 0 || p <= 0 {
		return 0
	}
	if p > 100 {
		p = 100
	}
	target := int64(math.Ceil(p / 100 * float64(total)))
	if target < 1 {
		target = 1
	}
	var cum int64
	lower := 0.0
	for i, c := range h.Counts {
		if c > 0 && cum+c >= target {
			if i >= len(h.Bounds) {
				return lower // +Inf 桶：保守返回下界
			}
			upper := float64(h.Bounds[i])
			frac := float64(target-cum) / float64(c)
			v := lower + (upper-lower)*frac
			if v < lower {
				v = lower
			}
			return v
		}
		cum += c
		if i < len(h.Bounds) {
			lower = float64(h.Bounds[i])
		}
	}
	return lower
}

// MetricKey 分钟级聚合维度键（Minute 格式 2006-01-02 15:04:00）。
type MetricKey struct {
	Minute      string
	Model       string
	SourceID    int
	SourceKeyID int
	UserID      int
	Protocol    string
}

// MetricRecord 单条请求日志对指标的贡献。
type MetricRecord struct {
	Success          bool
	LatencyMS        int
	TTFTMS           int
	PromptTokens     int
	CompletionTokens int
	CachedTokens     int
	Cost             float64
}

// MetricAgg 一个维度键的累计指标。
type MetricAgg struct {
	Total            int64
	OK               int64
	Fail             int64
	LatencySumMS     int64
	TTFTSumMS        int64
	TTFTCount        int64
	PromptTokens     int64
	CompletionTokens int64
	CachedTokens     int64
	Cost             float64
	MaxConcurrency   int
	AvgConcurrency   float64
	Histogram        Histogram
}

// Add 累加一条记录。
//
// 口径：延迟只计 response_ms>0（0ms 立即拒绝不参与均值/分位）；
// TTFT 只计 ttft_ms>0（非流式 -1 与未捕获 0 不参与）。
func (m *MetricAgg) Add(rec MetricRecord) {
	m.Total++
	if rec.Success {
		m.OK++
	} else {
		m.Fail++
	}
	if rec.LatencyMS > 0 {
		m.LatencySumMS += int64(rec.LatencyMS)
		m.Histogram.Add(int64(rec.LatencyMS))
	}
	if rec.TTFTMS > 0 {
		m.TTFTSumMS += int64(rec.TTFTMS)
		m.TTFTCount++
	}
	m.PromptTokens += int64(rec.PromptTokens)
	m.CompletionTokens += int64(rec.CompletionTokens)
	m.CachedTokens += int64(rec.CachedTokens)
	m.Cost += rec.Cost
}

// Merge 合并另一聚合值（用于小时/日汇总）；AvgConcurrency 由调用方另行加权。
func (m *MetricAgg) Merge(o *MetricAgg) {
	if o == nil {
		return
	}
	m.Total += o.Total
	m.OK += o.OK
	m.Fail += o.Fail
	m.LatencySumMS += o.LatencySumMS
	m.TTFTSumMS += o.TTFTSumMS
	m.TTFTCount += o.TTFTCount
	m.PromptTokens += o.PromptTokens
	m.CompletionTokens += o.CompletionTokens
	m.CachedTokens += o.CachedTokens
	m.Cost += o.Cost
	if o.MaxConcurrency > m.MaxConcurrency {
		m.MaxConcurrency = o.MaxConcurrency
	}
	m.Histogram.Merge(o.Histogram)
}
