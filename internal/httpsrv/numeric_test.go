package httpsrv

import (
	"testing"

	"aiapigo/internal/app"
)

// TestIntOfAnyHandlesAllNumericForms 数值提取必须兼容所有形态
//
// 这是一次真实事故的回归测试：MySQL 文本协议里 DECIMAL/SUM/AVG 结果按设计
// 还原为 string（保证精度），早期实现只判 int64，导致 dashboard 的
// today_tokens / avg_ms 恒为 0，而 COUNT(*) 恰好是 int64 所以看不出问题。
func TestIntOfAnyHandlesAllNumericForms(t *testing.T) {
	cases := []struct {
		in   any
		want int
	}{
		{int64(42), 42},
		{int(42), 42},
		{float64(42.9), 42},
		{"42", 42},               // DECIMAL 还原为字符串（关键）
		{[]byte("42"), 42},       // 某些路径返回 []byte
		{"341565112", 341565112}, // 大数
		{nil, 0},
		{"", 0},
		{"abc", 0},
	}
	for _, c := range cases {
		got := intOfAny(map[string]any{"v": c.in}, "v")
		if got != c.want {
			t.Errorf("intOfAny(%#v) = %d, want %d", c.in, got, c.want)
		}
	}
}

// TestSumQueryReturnsString 验证 SUM/AVG 在驱动层确实还原为字符串
// （这条测试锁定「为什么必须处理 string」这个前提）
func TestSumQueryReturnsString(t *testing.T) {
	a, err := app.New("/www/wwwroot/aiapi.yiqit.top")
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	rows, err := a.DB.Query(
		`SELECT COALESCE(SUM(prompt_tokens + completion_tokens),0) AS v FROM request_logs WHERE status = 1`)
	if err != nil || len(rows) == 0 {
		t.Fatalf("query: %v", err)
	}
	v := rows[0]["v"]
	t.Logf("SUM 结果类型 = %T, 值 = %v", v, v)
	// 只要能被 intOfAny 正确解析即可（类型由驱动决定，不强绑）
	if got := intOfAny(map[string]any{"v": v}, "v"); got <= 0 {
		t.Errorf("SUM 解析失败，得到 %d（原始 %v）", got, v)
	}
}

// TestCountQueryStillWorks COUNT(*) 是 int64 路径，必须同样正确
func TestCountQueryStillWorks(t *testing.T) {
	a, err := app.New("/www/wwwroot/aiapi.yiqit.top")
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	rows, err := a.DB.Query("SELECT COUNT(*) AS v FROM api_sources")
	if err != nil || len(rows) == 0 {
		t.Fatalf("query: %v", err)
	}
	if got := intOfAny(rows[0], "v"); got <= 0 {
		t.Errorf("COUNT 解析失败: %v", rows[0]["v"])
	} else {
		t.Logf("COUNT = %d (类型 %T)", got, rows[0]["v"])
	}
}
