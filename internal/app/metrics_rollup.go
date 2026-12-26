// 阶段 8 T8.5/T8.7/T8.8：分钟指标聚合、小时/日汇总与调度挂载。
//
// 幂等策略：每次重算最近若干完整窗口，覆盖式 UPSERT；并发采样的空维度
// 汇总行（model=” 且 source/key/user 均为 0）不被分钟重算删除。
package app

import (
	"log"
	"sort"
	"strings"
	"time"
)

const (
	// metricsRollupEnabledKey 指标聚合与并发采样总开关（settings，默认 0=关闭）
	metricsRollupEnabledKey = "metrics_rollup_enabled"
	// metricsMinuteRecompute 每次重算的完整分钟数（覆盖迟到日志）
	metricsMinuteRecompute = 5
	// metricsHourRecompute 每次重算的完整小时数
	metricsHourRecompute = 2
	// metricsDayRecompute 每次重算的完整天数
	metricsDayRecompute = 1
)

// metricLogRow request_logs 中参与聚合的一行（纯值，便于单测）。
type metricLogRow struct {
	CreatedAt        string
	Success          bool
	LatencyMS        int
	TTFTMS           int
	PromptTokens     int
	CompletionTokens int
	CachedTokens     int
	Cost             float64
	Model            string
	SourceID         int
	SourceKeyID      int
	UserID           int
	Protocol         string
}

// metricMinuteRow metrics_minute 的一行（小时/日汇总的输入）。
type metricMinuteRow struct {
	Minute           string
	Model            string
	SourceID         int
	SourceKeyID      int
	UserID           int
	Protocol         string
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
	Histogram        string
}

// metricBucketAgg 小时/日汇总累加器：指标合并 + 并发加权平均。
type metricBucketAgg struct {
	agg        MetricAgg
	concSum    float64
	concWeight float64
}

// parseMinuteKey 把 created_at 文本截断到分钟键（2006-01-02 15:04:00）。
func parseMinuteKey(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 16 {
		return "", false
	}
	t := strings.Replace(s[:16], "T", " ", 1)
	if t[4] != '-' || t[7] != '-' || t[10] != ' ' || t[13] != ':' {
		return "", false
	}
	return t + ":00", true
}

// aggregateMinuteRows 按维度键聚合日志行（延迟/TTFT 口径见 MetricAgg.Add）。
func aggregateMinuteRows(rows []metricLogRow) map[MetricKey]*MetricAgg {
	out := map[MetricKey]*MetricAgg{}
	for _, r := range rows {
		minute, ok := parseMinuteKey(r.CreatedAt)
		if !ok {
			continue
		}
		key := MetricKey{
			Minute:      minute,
			Model:       truncateUTF8(r.Model, 100),
			SourceID:    r.SourceID,
			SourceKeyID: r.SourceKeyID,
			UserID:      r.UserID,
			Protocol:    truncateUTF8(r.Protocol, 16),
		}
		agg := out[key]
		if agg == nil {
			agg = &MetricAgg{Histogram: NewHistogram()}
			out[key] = agg
		}
		agg.Add(MetricRecord{
			Success:          r.Success,
			LatencyMS:        r.LatencyMS,
			TTFTMS:           r.TTFTMS,
			PromptTokens:     r.PromptTokens,
			CompletionTokens: r.CompletionTokens,
			CachedTokens:     r.CachedTokens,
			Cost:             r.Cost,
		})
	}
	return out
}

// truncateMinute 本地时区的分钟起点（避免 Truncate 受非整分时区影响）。
func truncateMinute(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, t.Location())
}

// truncateHour 本地时区的整点起点。
func truncateHour(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, t.Location())
}

// truncateDay 本地时区的零点起点。
func truncateDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// completeMinuteWindow 最近 n 个完整分钟的 [from, to) 区间。
func completeMinuteWindow(now time.Time, n int) (from, to time.Time) {
	if n < 1 {
		n = 1
	}
	to = truncateMinute(now)
	from = to.Add(-time.Duration(n) * time.Minute)
	return from, to
}

// metricHourBucket 分钟键 → 小时桶（2006-01-02 15:00:00）。
func metricHourBucket(minute string) string {
	if len(minute) < 16 {
		return ""
	}
	return minute[:13] + ":00:00"
}

// metricDayBucket 分钟键 → 日桶（2006-01-02）。
func metricDayBucket(minute string) string {
	if len(minute) < 10 {
		return ""
	}
	return minute[:10]
}

// parseMetricMinuteRow 把查询行还原为 metricMinuteRow。
func parseMetricMinuteRow(m map[string]any) metricMinuteRow {
	return metricMinuteRow{
		Minute:           strOf(m, "minute"),
		Model:            strOf(m, "model"),
		SourceID:         intOf(m, "source_id"),
		SourceKeyID:      intOf(m, "source_key_id"),
		UserID:           intOf(m, "user_id"),
		Protocol:         strOf(m, "protocol"),
		Total:            int64(intOf(m, "total")),
		OK:               int64(intOf(m, "ok")),
		Fail:             int64(intOf(m, "fail")),
		LatencySumMS:     int64(intOf(m, "latency_sum_ms")),
		TTFTSumMS:        int64(intOf(m, "ttft_sum_ms")),
		TTFTCount:        int64(intOf(m, "ttft_count")),
		PromptTokens:     int64(intOf(m, "prompt_tokens")),
		CompletionTokens: int64(intOf(m, "completion_tokens")),
		CachedTokens:     int64(intOf(m, "cached_tokens")),
		Cost:             floatOf(m, "cost"),
		MaxConcurrency:   intOf(m, "max_concurrency"),
		AvgConcurrency:   floatOf(m, "avg_concurrency"),
		Histogram:        strOf(m, "histogram"),
	}
}

// addMinute 把一条分钟行累加到小时/日桶；avg_concurrency 按 total 加权。
func (b *metricBucketAgg) addMinute(r metricMinuteRow) {
	b.agg.Total += r.Total
	b.agg.OK += r.OK
	b.agg.Fail += r.Fail
	b.agg.LatencySumMS += r.LatencySumMS
	b.agg.TTFTSumMS += r.TTFTSumMS
	b.agg.TTFTCount += r.TTFTCount
	b.agg.PromptTokens += r.PromptTokens
	b.agg.CompletionTokens += r.CompletionTokens
	b.agg.CachedTokens += r.CachedTokens
	b.agg.Cost += r.Cost
	if r.MaxConcurrency > b.agg.MaxConcurrency {
		b.agg.MaxConcurrency = r.MaxConcurrency
	}
	weight := float64(r.Total)
	if weight <= 0 {
		weight = 1
	}
	b.concSum += r.AvgConcurrency * weight
	b.concWeight += weight
	if r.Histogram != "" {
		b.agg.Histogram.Merge(UnmarshalHistogram(r.Histogram))
	}
}

// avgConcurrency 加权平均并发。
func (b *metricBucketAgg) avgConcurrency() float64 {
	if b.concWeight <= 0 {
		return 0
	}
	return b.concSum / b.concWeight
}

// aggregateMinuteRowsToBuckets 把分钟行按小时/日桶聚合。
func aggregateMinuteRowsToBuckets(rows []metricMinuteRow, bucketOf func(string) string) map[MetricKey]*metricBucketAgg {
	out := map[MetricKey]*metricBucketAgg{}
	for _, r := range rows {
		bucket := bucketOf(r.Minute)
		if bucket == "" {
			continue
		}
		key := MetricKey{
			Minute:      bucket,
			Model:       r.Model,
			SourceID:    r.SourceID,
			SourceKeyID: r.SourceKeyID,
			UserID:      r.UserID,
			Protocol:    r.Protocol,
		}
		b := out[key]
		if b == nil {
			b = &metricBucketAgg{agg: MetricAgg{Histogram: NewHistogram()}}
			out[key] = b
		}
		b.addMinute(r)
	}
	return out
}

// sortedMetricKeys 排序维度键，保证写入顺序稳定、便于测试。
func sortedMetricKeys(m map[MetricKey]*MetricAgg) []MetricKey {
	keys := make([]MetricKey, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.Minute != b.Minute {
			return a.Minute < b.Minute
		}
		if a.Model != b.Model {
			return a.Model < b.Model
		}
		if a.SourceID != b.SourceID {
			return a.SourceID < b.SourceID
		}
		if a.SourceKeyID != b.SourceKeyID {
			return a.SourceKeyID < b.SourceKeyID
		}
		if a.UserID != b.UserID {
			return a.UserID < b.UserID
		}
		return a.Protocol < b.Protocol
	})
	return keys
}

// metricsMinuteUpsertSQL 分钟行覆盖写：冲突时不改 max/avg_concurrency（留给并发采样）。
const metricsMinuteUpsertSQL = `INSERT INTO metrics_minute
	(minute, model, source_id, source_key_id, user_id, protocol,
	 total, ok, fail, latency_sum_ms, ttft_sum_ms, ttft_count,
	 prompt_tokens, completion_tokens, cached_tokens, cost, histogram)
	VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	ON DUPLICATE KEY UPDATE
	 total = VALUES(total), ok = VALUES(ok), fail = VALUES(fail),
	 latency_sum_ms = VALUES(latency_sum_ms), ttft_sum_ms = VALUES(ttft_sum_ms),
	 ttft_count = VALUES(ttft_count), prompt_tokens = VALUES(prompt_tokens),
	 completion_tokens = VALUES(completion_tokens), cached_tokens = VALUES(cached_tokens),
	 cost = VALUES(cost), histogram = VALUES(histogram)`

// rollupMetricsMinute 重算最近 5 个完整分钟的 metrics_minute（覆盖式，幂等）。
func (a *App) rollupMetricsMinute(now time.Time) {
	if a == nil || a.DB == nil {
		return
	}
	loc := a.locOrUTC()
	from, to := completeMinuteWindow(now.In(loc), metricsMinuteRecompute)
	protoExpr := "COALESCE(r.protocol_in, '')"
	if a.columnExists("request_logs", "protocol") {
		protoExpr = "COALESCE(NULLIF(r.protocol, ''), r.protocol_in, '')"
	}
	rows, err := a.DB.Query(
		`SELECT r.created_at, r.status, r.response_ms, r.ttft_ms, r.prompt_tokens,
		        r.completion_tokens, r.cached_tokens, r.cost, r.model,
		        COALESCE(r.source_id, 0) AS source_id,
		        COALESCE(r.source_key_id, 0) AS source_key_id,
		        COALESCE(k.user_id, 0) AS user_id,
		        `+protoExpr+` AS protocol
		   FROM request_logs r
		   LEFT JOIN client_keys k ON k.id = r.client_key_id
		  WHERE r.created_at >= ? AND r.created_at < ? AND r.status <> 2`,
		from.Format("2006-01-02 15:04:05"), to.Format("2006-01-02 15:04:05"))
	if err != nil {
		log.Printf("[metrics] 读取 request_logs 失败，跳过分钟聚合：%v", err)
		return
	}
	parsed := make([]metricLogRow, 0, len(rows))
	for _, m := range rows {
		parsed = append(parsed, metricLogRow{
			CreatedAt:        strOf(m, "created_at"),
			Success:          intOf(m, "status") == 1,
			LatencyMS:        intOf(m, "response_ms"),
			TTFTMS:           intOf(m, "ttft_ms"),
			PromptTokens:     intOf(m, "prompt_tokens"),
			CompletionTokens: intOf(m, "completion_tokens"),
			CachedTokens:     intOf(m, "cached_tokens"),
			Cost:             floatOf(m, "cost"),
			Model:            strOf(m, "model"),
			SourceID:         intOf(m, "source_id"),
			SourceKeyID:      intOf(m, "source_key_id"),
			UserID:           intOf(m, "user_id"),
			Protocol:         strOf(m, "protocol"),
		})
	}
	aggs := aggregateMinuteRows(parsed)
	// 重算前删掉窗口内非空维度行（保留并发采样的空维度汇总行），再覆盖写入
	for m := from; m.Before(to); m = m.Add(time.Minute) {
		minute := m.Format("2006-01-02 15:04:00")
		if _, _, err := a.DB.Exec(
			`DELETE FROM metrics_minute WHERE minute = ?
			   AND (model <> '' OR source_id <> 0 OR source_key_id <> 0 OR user_id <> 0 OR protocol <> '')`,
			minute); err != nil {
			log.Printf("[metrics] 清理 metrics_minute 失败（%s）：%v", minute, err)
			return
		}
	}
	for _, key := range sortedMetricKeys(aggs) {
		agg := aggs[key]
		if _, _, err := a.DB.Exec(metricsMinuteUpsertSQL,
			key.Minute, key.Model, key.SourceID, key.SourceKeyID, key.UserID, key.Protocol,
			agg.Total, agg.OK, agg.Fail, agg.LatencySumMS, agg.TTFTSumMS, agg.TTFTCount,
			agg.PromptTokens, agg.CompletionTokens, agg.CachedTokens, agg.Cost,
			MarshalHistogram(agg.Histogram)); err != nil {
			log.Printf("[metrics] 写 metrics_minute 失败：%v", err)
			return
		}
	}
}

// rollupMetricsHourly 重算最近 2 个完整小时的 metrics_hourly。
func (a *App) rollupMetricsHourly(now time.Time) {
	if a == nil || a.DB == nil {
		return
	}
	loc := a.locOrUTC()
	to := truncateHour(now.In(loc))
	from := to.Add(-time.Duration(metricsHourRecompute) * time.Hour)
	a.rollupMetricsBucket("metrics_hourly", "hour", from, to, loc, metricHourBucket)
}

// rollupMetricsDaily 重算最近 1 个完整日的 metrics_daily。
func (a *App) rollupMetricsDaily(now time.Time) {
	if a == nil || a.DB == nil {
		return
	}
	loc := a.locOrUTC()
	to := truncateDay(now.In(loc))
	from := to.AddDate(0, 0, -metricsDayRecompute)
	a.rollupMetricsBucket("metrics_daily", "day", from, to, loc, metricDayBucket)
}

// rollupMetricsBucket 从 metrics_minute 聚合写小时/日表（table/col 为内部常量）。
func (a *App) rollupMetricsBucket(table, col string, from, to time.Time, loc *time.Location,
	bucketOf func(string) string) {
	rows, err := a.DB.Query(
		`SELECT minute, model, source_id, source_key_id, user_id, protocol,
		        total, ok, fail, latency_sum_ms, ttft_sum_ms, ttft_count,
		        prompt_tokens, completion_tokens, cached_tokens, cost,
		        max_concurrency, avg_concurrency, histogram
		   FROM metrics_minute WHERE minute >= ? AND minute < ?`,
		from.In(loc).Format("2006-01-02 15:04:05"), to.In(loc).Format("2006-01-02 15:04:05"))
	if err != nil {
		log.Printf("[metrics] 读取 metrics_minute 失败，跳过 %s 汇总：%v", table, err)
		return
	}
	parsed := make([]metricMinuteRow, 0, len(rows))
	for _, m := range rows {
		parsed = append(parsed, parseMetricMinuteRow(m))
	}
	buckets := aggregateMinuteRowsToBuckets(parsed, bucketOf)

	fromKey := bucketOf(from.In(loc).Format("2006-01-02 15:04:05"))
	toKey := bucketOf(to.In(loc).Format("2006-01-02 15:04:05"))
	if fromKey == "" || toKey == "" {
		return
	}
	if _, _, err := a.DB.Exec("DELETE FROM "+table+" WHERE "+col+" >= ? AND "+col+" < ?",
		fromKey, toKey); err != nil {
		log.Printf("[metrics] 清理 %s 失败：%v", table, err)
		return
	}
	upsert := "INSERT INTO " + table + " (" + col + `, model, source_id, source_key_id, user_id, protocol,
		 total, ok, fail, latency_sum_ms, ttft_sum_ms, ttft_count,
		 prompt_tokens, completion_tokens, cached_tokens, cost,
		 max_concurrency, avg_concurrency, histogram)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON DUPLICATE KEY UPDATE
		 total = VALUES(total), ok = VALUES(ok), fail = VALUES(fail),
		 latency_sum_ms = VALUES(latency_sum_ms), ttft_sum_ms = VALUES(ttft_sum_ms),
		 ttft_count = VALUES(ttft_count), prompt_tokens = VALUES(prompt_tokens),
		 completion_tokens = VALUES(completion_tokens), cached_tokens = VALUES(cached_tokens),
		 cost = VALUES(cost), max_concurrency = VALUES(max_concurrency),
		 avg_concurrency = VALUES(avg_concurrency), histogram = VALUES(histogram)`

	keys := make([]MetricKey, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.Minute != b.Minute {
			return a.Minute < b.Minute
		}
		if a.Model != b.Model {
			return a.Model < b.Model
		}
		if a.SourceID != b.SourceID {
			return a.SourceID < b.SourceID
		}
		if a.SourceKeyID != b.SourceKeyID {
			return a.SourceKeyID < b.SourceKeyID
		}
		if a.UserID != b.UserID {
			return a.UserID < b.UserID
		}
		return a.Protocol < b.Protocol
	})
	for _, key := range keys {
		b := buckets[key]
		if _, _, err := a.DB.Exec(upsert,
			key.Minute, key.Model, key.SourceID, key.SourceKeyID, key.UserID, key.Protocol,
			b.agg.Total, b.agg.OK, b.agg.Fail, b.agg.LatencySumMS, b.agg.TTFTSumMS, b.agg.TTFTCount,
			b.agg.PromptTokens, b.agg.CompletionTokens, b.agg.CachedTokens, b.agg.Cost,
			b.agg.MaxConcurrency, roundTo(b.avgConcurrency(), 2),
			MarshalHistogram(b.agg.Histogram)); err != nil {
			log.Printf("[metrics] 写 %s 失败：%v", table, err)
			return
		}
	}
}

// maybeMetricsRollup 巡检池挂载点：重算指标并启动并发采样（settings 开关控制，默认关）。
func (s *Scheduler) maybeMetricsRollup() {
	if s == nil || s.app == nil || s.app.DB == nil {
		return
	}
	if s.app.SettingInt(metricsRollupEnabledKey, 0) != 1 {
		return
	}
	now := s.app.Now()
	s.app.rollupMetricsMinute(now)
	s.app.rollupMetricsHourly(now)
	s.app.rollupMetricsDaily(now)
	s.ensureMetricsConcurrencySampler()
}
