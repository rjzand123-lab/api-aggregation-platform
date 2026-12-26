// 阶段 8 T8.9/T8.10：错误诊断与 Token 差异的纯函数测试（不依赖 DB）。
package app

import (
	"testing"
	"time"
)

// TestErrorClassBucketMapping 错误桶映射：优先 error_reason，其次 upstream_status 兜底。
func TestErrorClassBucketMapping(t *testing.T) {
	cases := []struct {
		reason string
		status int
		want   string
	}{
		{ErrReasonUpstreamTimeout, 0, "upstream_timeout"},
		{ErrReasonUpstreamRateLimit, 0, "upstream_rate_limit"},
		{ErrReasonUpstreamAuth, 0, "upstream_auth"},
		{ErrReasonUpstreamModelMissing, 0, "upstream_model_not_found"},
		{ErrReasonClientCancel, 0, "client_cancel"},
		{ErrReasonLocalBlock, 0, "local_block"},
		{ErrReasonUpstreamError, 0, "upstream_error"},
		{ErrReasonEmpty, 0, "upstream_error"},
		{ErrReasonNoSource, 0, "no_source"},
		{"", 429, "upstream_rate_limit"},
		{"", 401, "upstream_auth"},
		{"", 403, "upstream_auth"},
		{"", 404, "upstream_model_not_found"},
		{"", 502, "upstream_error"},
		{"", 0, "unknown"},
		{"", 200, "unknown"},
	}
	for _, c := range cases {
		if got := ErrorClassBucket(c.reason, c.status); got != c.want {
			t.Errorf("ErrorClassBucket(%q,%d)=%q，期望 %q", c.reason, c.status, got, c.want)
		}
	}
}

// TestComputeTokenDiff Normal/超阈值/缺失 usage/分母 0 四种口径。
func TestComputeTokenDiff(t *testing.T) {
	if diff, bad := ComputeTokenDiff(100, 50, 0, 100, 50, 0, 20); bad || diff != 0 {
		t.Fatalf("一致应不异常，实际 diff=%v bad=%v", diff, bad)
	}
	if diff, bad := ComputeTokenDiff(100, 0, 0, 80, 0, 0, 20); diff != 25 || !bad {
		t.Fatalf("25%% 超 20%% 应异常：diff=%v bad=%v", diff, bad)
	}
	if _, bad := ComputeTokenDiff(100, 0, 0, 100, 0, 0, 0); bad {
		t.Fatal("差异 0 不异常")
	}
	if diff, bad := ComputeTokenDiff(200, 0, 0, 100, 0, 0, 20); !bad || diff != 100 {
		t.Fatalf("超阈值应异常且 diff=100，实际 diff=%v bad=%v", diff, bad)
	}
	if _, bad := ComputeTokenDiff(0, 0, 0, 0, 0, 0, 20); bad {
		t.Fatal("缺失 usage 不应判异常")
	}
	if diff, bad := ComputeTokenDiff(50, 0, 0, 0, 0, 0, 20); !bad || diff != 100 {
		t.Fatalf("分母 0 应判 100%% 异常，实际 diff=%v bad=%v", diff, bad)
	}
	if _, bad := ComputeTokenDiff(-1, 0, 0, 100, 0, 0, 20); bad {
		t.Fatal("负值不应判异常")
	}
}

// TestDiagnoseFilterNormalize 默认值与钳制：Hours/Limit 边界、时间补齐与交换。
func TestDiagnoseFilterNormalize(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	f := DiagnoseFilter{}.Normalize(now)
	if f.Hours != 24 || f.Limit != 50 {
		t.Fatalf("默认应为 Hours=24 Limit=50，实际 %d/%d", f.Hours, f.Limit)
	}
	if !f.To.Equal(now) || !f.From.Equal(now.Add(-24*time.Hour)) {
		t.Fatalf("默认时间窗应最近 24h：%v ~ %v", f.From, f.To)
	}
	if f := (DiagnoseFilter{Hours: 99999, Limit: 99999}).Normalize(now); f.Hours != 720 || f.Limit != 200 {
		t.Fatalf("上限钳制应 720/200，实际 %d/%d", f.Hours, f.Limit)
	}
	if f := (DiagnoseFilter{Hours: -5, Limit: -1}).Normalize(now); f.Hours != 1 || f.Limit != 50 {
		t.Fatalf("下限钳制应 1/50，实际 %d/%d", f.Hours, f.Limit)
	}
	to := now.Add(-time.Hour)
	if f := (DiagnoseFilter{To: to, Hours: 2}).Normalize(now); !f.From.Equal(to.Add(-2 * time.Hour)) {
		t.Fatalf("只给 To 时 From 应回推 Hours：%v", f.From)
	}
	from := now.Add(-3 * time.Hour)
	if f := (DiagnoseFilter{From: from}).Normalize(now); !f.To.Equal(now) {
		t.Fatalf("只给 From 时 To 应为 now：%v", f.To)
	}
	if f := (DiagnoseFilter{From: now, To: now.Add(-time.Hour)}).Normalize(now); f.From.After(f.To) {
		t.Fatal("From 应不晚于 To")
	}
	if f := (DiagnoseFilter{Model: "  gpt-4o  "}).Normalize(now); f.Model != "gpt-4o" {
		t.Fatalf("Model 应去空白，实际 %q", f.Model)
	}
}

// TestDiagnoseNoDBNotPanic 无 DB 时各统计接口返回空结构不 panic。
func TestDiagnoseNoDBNotPanic(t *testing.T) {
	a := &App{}
	if out, err := a.DiagnoseErrors(DiagnoseFilter{}); err != nil || out == nil {
		t.Fatalf("无 DB DiagnoseErrors 应返回空结构：%v %v", out, err)
	}
	if out, err := a.TokenDiffReport(DiagnoseFilter{}, 20); err != nil || out == nil {
		t.Fatalf("无 DB TokenDiffReport 应返回空结构：%v %v", out, err)
	}
	if out, err := a.ProviderAccountStats(DiagnoseFilter{}); err != nil || out == nil {
		t.Fatalf("无 DB ProviderAccountStats 应返回空结构：%v %v", out, err)
	}
	if out, err := a.UsageCostStats(DiagnoseFilter{}); err != nil || out == nil {
		t.Fatalf("无 DB UsageCostStats 应返回空结构：%v %v", out, err)
	}
	if fired, resolved := a.EvaluateAlerts(time.Now()); fired != 0 || resolved != 0 {
		t.Fatalf("无 DB EvaluateAlerts 应 0/0，实际 %d/%d", fired, resolved)
	}
	if _, _, err := a.AlertsList(-1, 10, 0); err != nil {
		t.Fatalf("无 DB AlertsList 不应报错：%v", err)
	}
	if err := a.AlertAck(1, 1); err == nil {
		t.Fatal("无 DB AlertAck 应返回错误（拒绝而非静默成功）")
	}
}
