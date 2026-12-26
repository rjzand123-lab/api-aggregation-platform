// 阶段 8 T8.14：告警规则评估的纯函数与参数校验测试（不依赖 DB）。
package app

import (
	"strings"
	"testing"
	"time"
)

// TestEvalOperatorCases 阈值比较：gt/gte/lt/lte 边界与未知操作符。
func TestEvalOperatorCases(t *testing.T) {
	cases := []struct {
		op        string
		v, th     float64
		wantMatch bool
	}{
		{"gt", 1.1, 1.0, true},
		{"gt", 1.0, 1.0, false},
		{"gte", 1.0, 1.0, true},
		{"gte", 0.9, 1.0, false},
		{"lt", 0.5, 1.0, true},
		{"lt", 1.0, 1.0, false},
		{"lte", 1.0, 1.0, true},
		{"lte", 1.1, 1.0, false},
		{"unknown", 0, 0, false},
		{"", 5, 1, false},
	}
	for _, c := range cases {
		if got := EvalOperator(c.op, c.v, c.th); got != c.wantMatch {
			t.Errorf("EvalOperator(%q, %v, %v)=%v，期望 %v", c.op, c.v, c.th, got, c.wantMatch)
		}
	}
}

// TestAlertFingerprintStable 指纹：同规则同维度稳定；维度或规则变化则不同。
func TestAlertFingerprintStable(t *testing.T) {
	a := AlertFingerprint(1, `{"source_id":3}`)
	b := AlertFingerprint(1, ` {"source_id":3} `)
	if a != b {
		t.Fatalf("同规则同维度（含空白差）指纹应一致：%s vs %s", a, b)
	}
	if len(a) != 16 {
		t.Fatalf("指纹应为 16 位 hex，实际 %d: %s", len(a), a)
	}
	if a == AlertFingerprint(1, `{"source_id":4}`) {
		t.Fatal("不同维度必须得到不同指纹")
	}
	if a == AlertFingerprint(2, `{"source_id":3}`) {
		t.Fatal("不同规则必须得到不同指纹")
	}
}

// TestAlertForTrackerForSec 持续窗口：首次满足计时，未满 for_sec 不触发，满后才触发，clear 后重计。
func TestAlertForTrackerForSec(t *testing.T) {
	tr := &alertForTracker{}
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	if tr.satisfied("fp1", now, 60) {
		t.Fatal("首次满足未满 for_sec 不应触发")
	}
	if tr.satisfied("fp1", now.Add(30*time.Second), 60) {
		t.Fatal("30s 时不应触发")
	}
	if !tr.satisfied("fp1", now.Add(60*time.Second), 60) {
		t.Fatal("满 60s 应触发")
	}
	tr.clear("fp1")
	if tr.satisfied("fp1", now.Add(90*time.Second), 60) {
		t.Fatal("clear 后应重新计时，不应立即触发")
	}
	if !tr.satisfied("fp2", now, 0) {
		t.Fatal("for_sec=0 应立即触发")
	}
}

// TestParseAlertRuleInputValidation 规则输入白名单校验与钳制。
func TestParseAlertRuleInputValidation(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{
			"name": "错误率高", "metric": "error_rate", "operator": "gt", "threshold": 0.2,
			"dimension": `{"source_id":3}`, "window_sec": 300, "for_sec": 60,
			"severity": 2, "enabled": 1, "cooldown_sec": 600,
		}
	}
	rl, err := parseAlertRuleInput(base())
	if err != nil {
		t.Fatalf("合法输入不应报错：%v", err)
	}
	if rl.Metric != "error_rate" || rl.Threshold != 0.2 || rl.Dimension != `{"source_id":3}` {
		t.Fatalf("解析结果不符：%+v", rl)
	}
	bad := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"非法metric", func(m map[string]any) { m["metric"] = "drop_table" }},
		{"非法operator", func(m map[string]any) { m["operator"] = "eq" }},
		{"空名称", func(m map[string]any) { m["name"] = "  " }},
		{"名前100字符", func(m map[string]any) { m["name"] = strings.Repeat("长", 101) }},
		{"非法dimension", func(m map[string]any) { m["dimension"] = "not-json" }},
		{"NaN阈值", func(m map[string]any) { m["threshold"] = "abc" }},
	}
	for _, c := range bad {
		m := base()
		c.mutate(m)
		if _, perr := parseAlertRuleInput(m); perr == nil {
			t.Errorf("%s 应被拒绝", c.name)
		}
	}
	m := base()
	m["window_sec"] = 1
	m["for_sec"] = 999999
	m["severity"] = 9
	m["enabled"] = 99
	m["cooldown_sec"] = -1
	m["dimension"] = ""
	rl, err = parseAlertRuleInput(m)
	if err != nil {
		t.Fatalf("越界值应钳制而非报错：%v", err)
	}
	if rl.WindowSec != 300 || rl.ForSec != 60 || rl.Severity != 2 || rl.Enabled != 1 || rl.CooldownSec != 600 {
		t.Fatalf("越界值未回退默认：%+v", rl)
	}
	if rl.Dimension != "{}" {
		t.Fatalf("空 dimension 应归一为 {}，实际 %q", rl.Dimension)
	}
}

// TestClampAlertInt 整型钳制。
func TestClampAlertInt(t *testing.T) {
	if got := clampAlertInt(5, 1, 10, 3); got != 5 {
		t.Fatalf("范围内应原样返回，实际 %d", got)
	}
	if got := clampAlertInt(0, 1, 10, 3); got != 3 {
		t.Fatalf("越界应回退默认，实际 %d", got)
	}
	if got := clampAlertInt(99, 1, 10, 3); got != 3 {
		t.Fatalf("越界应回退默认，实际 %d", got)
	}
}
