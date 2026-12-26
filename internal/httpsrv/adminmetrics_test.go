// 阶段 8 T8.9-T8.13：管理端诊断接口 query 解析测试（纯函数，不依赖 DB）。
package httpsrv

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestDiagnoseFilterFromQuery 时间/维度/分页参数解析：白名单、非法值回落、截断。
func TestDiagnoseFilterFromQuery(t *testing.T) {
	mk := func(q string) *http.Request {
		return httptest.NewRequest(http.MethodGet, "/api/admin?route=diagnose_errors&"+q, nil)
	}
	f := diagnoseFilterFromQuery(mk("hours=6&model=gpt-4o&source_id=3&account_id=4&user_id=5&limit=10"))
	if f.Hours != 6 || f.Model != "gpt-4o" || f.SourceID != 3 || f.AccountID != 4 || f.UserID != 5 || f.Limit != 10 {
		t.Fatalf("参数解析不符：%+v", f)
	}
	f = diagnoseFilterFromQuery(mk("hours=abc&source_id=-1&limit=xyz"))
	if f.Hours != 0 || f.SourceID != 0 || f.Limit != 0 {
		t.Fatalf("非法整型应回落 0，实际 %+v", f)
	}
	long := make([]byte, 150)
	for i := range long {
		long[i] = 'a'
	}
	if f := diagnoseFilterFromQuery(mk("model=" + string(long))); len(f.Model) != 100 {
		t.Fatalf("model 应截断到 100，实际 %d", len(f.Model))
	}
}

// TestParseDiagnoseTime 时间参数兼容日期、日期时间、RFC3339 三种写法，非法返回 false。
func TestParseDiagnoseTime(t *testing.T) {
	if tm, ok := parseDiagnoseTime("2026-12-26"); !ok || tm.Year() != 2026 || tm.Month() != 12 || tm.Day() != 26 {
		t.Fatalf("日期解析失败：%v %v", tm, ok)
	}
	if tm, ok := parseDiagnoseTime("2026-12-26 08:30:00"); !ok || tm.Hour() != 8 || tm.Minute() != 30 {
		t.Fatalf("日期时间解析失败：%v %v", tm, ok)
	}
	if tm, ok := parseDiagnoseTime("2026-12-26T08:30:00+08:00"); !ok || tm.UTC().Hour() != 0 {
		t.Fatalf("RFC3339 解析失败：%v %v", tm, ok)
	}
	if _, ok := parseDiagnoseTime("not-a-time"); ok {
		t.Fatal("非法时间应返回 false")
	}
}

// TestDiagnoseTimeRoundTrip 解析结果可 Format 成 request_logs 的 SQL 时间格式。
func TestDiagnoseTimeRoundTrip(t *testing.T) {
	tm, ok := parseDiagnoseTime("2026-12-26 08:30:00")
	if !ok {
		t.Fatal("应能解析")
	}
	if got := tm.Format("2006-01-02 15:04:05"); got != "2026-12-26 08:30:00" {
		t.Fatalf("往返格式不符：%s", got)
	}
	if !tm.Equal(time.Date(2026, 12, 26, 8, 30, 0, 0, time.Local)) {
		t.Fatal("无时区输入应按本地时区解析")
	}
}
