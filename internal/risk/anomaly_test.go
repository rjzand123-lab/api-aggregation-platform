// 阶段 7 T7.10：异常消费检测规则单测。
//
// 覆盖：三类规则命中、阈值边界（倍数刚好达到/差一点不命中）、冷启动
// （基线样本不足不误报）、正常流量基线不误报、负/零配置不放大误报、
// detail 脱敏只含规则与数值。

package risk

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// 正常基线：每次请求平均 0.01 元，每 10 分钟平均 10 次请求
func normalBase(samples int) AnomalyBaseline {
	return AnomalyBaseline{
		AvgSpendPerRequest: 0.01,
		AvgReqPerWindow:    10,
		AvgUnitPrice:       0.01,
		Samples:            samples,
	}
}

// 样本工厂：amount 元/次，n 次，从 base 时刻起每秒一条
func samples(base time.Time, n int, amount float64, model string) []SpendSample {
	out := make([]SpendSample, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, SpendSample{
			At:     base.Add(time.Duration(i) * time.Second),
			Amount: amount,
			Model:  model,
			Tokens: 100,
		})
	}
	return out
}

// TestAnomalyNormalTrafficNotHit 正常流量基线：与基线一致的短窗不命中
func TestAnomalyNormalTrafficNotHit(t *testing.T) {
	win := samples(t0(), 10, 0.01, "gpt-4o")
	if hit := EvaluateAnomaly(win, normalBase(10), AnomalyConfig{}); hit != nil {
		t.Fatalf("与基线一致的流量不应命中，实际 %+v", hit)
	}
}

// TestAnomalySpendRateHit 短窗花费远超基线（比率 ≥ 5）→ spend_rate
func TestAnomalySpendRateHit(t *testing.T) {
	// 基线每次 0.01，10 次期望 0.10；实际每次 0.1 → 比率 10
	win := samples(t0(), 10, 0.1, "gpt-4o")
	hit := EvaluateAnomaly(win, normalBase(10), AnomalyConfig{})
	if hit == nil || hit.Rule != AnomalyRuleSpendRate {
		t.Fatalf("应命中 spend_rate，实际 %+v", hit)
	}
	if hit.Severity != 2 {
		t.Fatalf("spend_rate 应为 warn(2)，实际 %d", hit.Severity)
	}
}

// TestAnomalySpendRateBoundary 倍数刚好到达命中、差一点不命中
func TestAnomalySpendRateBoundary(t *testing.T) {
	// 约束说明：SpendFloor 默认 1 元，所以「恰好 5 倍」的场景要用足够大
	// 的基线构造，否则会先被下限拦住（验证不到倍率边界）。
	// 基线每次 0.02 → 期望 0.20；命中线 5 倍 = 1.00（同时满足 SpendFloor）。
	base := AnomalyBaseline{AvgSpendPerRequest: 0.02, AvgUnitPrice: 0.02, Samples: 10}
	atThreshold := samples(t0(), 10, 0.1, "gpt-4o") // 总 1.0 → 比率 5.0
	// 注意：10 个 0.1 的二进制求和是 0.9999999999999999，比 1.0 小。
	// 这正是需要浮点容差的原因——十进制小数在二进制里表示不精确。
	hit := EvaluateAnomaly(atThreshold, base, AnomalyConfig{})
	if hit == nil {
		t.Fatal("比率恰为阈值 5.0 应命中（浮点容差未生效）")
	}
	if hit.Rule != AnomalyRuleSpendRate {
		t.Fatalf("边界命中应为 spend_rate，实际 %+v", hit)
	}
	below := samples(t0(), 10, 0.099, "gpt-4o") // 总 0.99 → 比率 4.95
	if hit := EvaluateAnomaly(below, base, AnomalyConfig{}); hit != nil {
		t.Fatalf("比率 4.95 低于阈值不应命中，实际 %+v", hit)
	}
}

// TestAnomalySpendRateFloor 花费低于下限（SpendFloor）不判：小额波动不误报
func TestAnomalySpendRateFloor(t *testing.T) {
	// 基线每次 0.0001，10 次期望 0.001；实际每次 0.001 → 比率 10 但总额 0.01 < 1.0
	base := AnomalyBaseline{AvgSpendPerRequest: 0.0001, AvgUnitPrice: 0.0001, Samples: 10}
	win := samples(t0(), 10, 0.001, "gpt-4o")
	if hit := EvaluateAnomaly(win, base, AnomalyConfig{}); hit != nil {
		t.Fatalf("总额低于 SpendFloor 不应命中，实际 %+v", hit)
	}
}

// TestAnomalyColdStartNotHit 冷启动：基线样本数不足不判（新 Key 第一波不误报）
func TestAnomalyColdStartNotHit(t *testing.T) {
	win := samples(t0(), 10, 100, "gpt-4o") // 花费巨大但无历史
	if hit := EvaluateAnomaly(win, AnomalyBaseline{Samples: 2}, AnomalyConfig{}); hit != nil {
		t.Fatalf("基线样本不足不应命中，实际 %+v", hit)
	}
	// 样本数刚达到阈值 3 时应开始判定
	if hit := EvaluateAnomaly(win, normalBase(3), AnomalyConfig{}); hit == nil {
		t.Fatal("样本数达到阈值应开始判定")
	}
}

// TestAnomalyRequestBurstHit 短窗请求数远超基线 → req_burst（刷量）
func TestAnomalyRequestBurstHit(t *testing.T) {
	// 基线每窗 10 次；短窗 60 次（≥ RequestFloor=20，比率 6 ≥ 5）
	base := normalBase(10)
	base.AvgSpendPerRequest = 0 // 关掉速率分支，单独验证请求数规则
	base.AvgUnitPrice = 0
	win := samples(t0(), 60, 0.0001, "gpt-4o")
	hit := EvaluateAnomaly(win, base, AnomalyConfig{})
	if hit == nil || hit.Rule != AnomalyRuleRequestBurst {
		t.Fatalf("应命中 req_burst，实际 %+v", hit)
	}
	// 请求数低于 RequestFloor 不判（即使比率高）
	small := samples(t0(), 5, 0.0001, "gpt-4o")
	if hit := EvaluateAnomaly(small, base, AnomalyConfig{}); hit != nil {
		t.Fatalf("请求数低于下限不应命中，实际 %+v", hit)
	}
}

// TestAnomalyUnitPriceHit 异常模型单价：窗口平均单价远超基线单价 → unit_price
func TestAnomalyUnitPriceHit(t *testing.T) {
	// 基线单价 0.01；实际单价 0.2（比率 20）。配合关闭其它分支单独验证。
	base := AnomalyBaseline{AvgUnitPrice: 0.01, Samples: 10}
	win := samples(t0(), 10, 0.2, "gpt-4o")
	hit := EvaluateAnomaly(win, base, AnomalyConfig{})
	if hit == nil || hit.Rule != AnomalyRuleUnitPrice {
		t.Fatalf("应命中 unit_price，实际 %+v", hit)
	}
	// 单价低于 UnitPriceFloor 不判（防止极小值放大）
	low := samples(t0(), 10, 0.001, "gpt-4o")
	baseLow := AnomalyBaseline{AvgUnitPrice: 0.00001, Samples: 10}
	if hit := EvaluateAnomaly(low, baseLow, AnomalyConfig{}); hit != nil {
		t.Fatalf("单价低于下限不应命中，实际 %+v", hit)
	}
}

// TestAnomalyDailySpikeHit 单日消费相对基线突变 → daily_spike（high）
func TestAnomalyDailySpikeHit(t *testing.T) {
	// 基线日均 2 元，今日 10 元 → 比率 5 ≥ 4
	hit := EvaluateDailySpike(10, 2, 7, AnomalyConfig{})
	if hit == nil || hit.Rule != AnomalyRuleDailySpike {
		t.Fatalf("应命中 daily_spike，实际 %+v", hit)
	}
	if hit.Severity != 3 {
		t.Fatalf("daily_spike 应为 high(3)，实际 %d", hit.Severity)
	}
}

// TestAnomalyDailySpikeBoundary 边界与下限：低于倍数/低于 DailyFloor/样本不足都不命中
func TestAnomalyDailySpikeBoundary(t *testing.T) {
	// 恰好 4 倍命中
	if hit := EvaluateDailySpike(8, 2, 7, AnomalyConfig{}); hit == nil {
		t.Fatal("恰为阈值倍数应命中")
	}
	// 3.99 倍不命中
	if hit := EvaluateDailySpike(7.98, 2, 7, AnomalyConfig{}); hit != nil {
		t.Fatalf("低于阈值倍数不应命中，实际 %+v", hit)
	}
	// 今日花费低于 DailyFloor（5 元）不命中：小额不误报
	if hit := EvaluateDailySpike(4.9, 0.1, 7, AnomalyConfig{}); hit != nil {
		t.Fatalf("低于 DailyFloor 不应命中，实际 %+v", hit)
	}
	// 基线样本不足不命中
	if hit := EvaluateDailySpike(100, 2, 2, AnomalyConfig{}); hit != nil {
		t.Fatalf("基线样本不足不应命中，实际 %+v", hit)
	}
	// 基线 0（无历史）不命中：不做除法
	if hit := EvaluateDailySpike(100, 0, 7, AnomalyConfig{}); hit != nil {
		t.Fatalf("零基线不应命中，实际 %+v", hit)
	}
}

// TestAnomalyConfigNormalize nil/负阈值回退默认；显式 0 表示关闭对应规则。
//
// 为什么 0 是关闭而不是回退默认：倍率 0 若被当默认值，管理员就关不掉
// 误报多的规则；反过来「脏配置=0」的后果是不告警（漏报）而不是全网误报。
func TestAnomalyConfigNormalize(t *testing.T) {
	def := AnomalyDefaultConfig()
	got := AnomalyConfig{RateMultiplier: f(-1), Window: du(0), BaselineDays: i(-3)}.Normalize()
	if *got.RateMultiplier != *def.RateMultiplier || *got.Window != *def.Window || *got.BaselineDays != *def.BaselineDays {
		t.Fatalf("非法阈值应回退默认：%+v", got)
	}
	// 合法自定义值保留
	custom := AnomalyConfig{RateMultiplier: f(2.5), DailyMultiplier: f(2)}.Normalize()
	if *custom.RateMultiplier != 2.5 || *custom.DailyMultiplier != 2 {
		t.Fatalf("合法阈值被覆盖：%+v", custom)
	}
	// 显式 0 = 关闭规则：同样输入不再命中
	win := samples(t0(), 10, 0.1, "gpt-4o") // 无关闭时会命中 spend_rate
	if hit := EvaluateAnomaly(win, normalBase(10), AnomalyConfig{}); hit == nil {
		t.Fatal("基准场景应命中（用于对照）")
	}
	if hit := EvaluateAnomaly(win, normalBase(10), AnomalyConfig{RateMultiplier: f(0), UnitPriceMultiplier: f(0)}); hit != nil {
		t.Fatalf("显式关闭倍率规则后不应命中：%+v", hit)
	}
	// 脏配置下正常流量仍然不命中
	normal := samples(t0(), 10, 0.01, "gpt-4o")
	if hit := EvaluateAnomaly(normal, normalBase(10), AnomalyConfig{RateMultiplier: f(0), RequestMultiplier: f(0)}); hit != nil {
		t.Fatalf("脏阈值不应让正常流量命中：%+v", hit)
	}
}

// TestAnomalyEmptyInput 空样本不 panic、不命中
func TestAnomalyEmptyInput(t *testing.T) {
	if hit := EvaluateAnomaly(nil, normalBase(10), AnomalyConfig{}); hit != nil {
		t.Fatalf("空样本不应命中：%+v", hit)
	}
	if hit := EvaluateAnomaly([]SpendSample{{At: t0(), Amount: 0}}, normalBase(10), AnomalyConfig{}); hit != nil {
		t.Fatalf("零消费不应命中：%+v", hit)
	}
}

// TestAnomalyDetail 命中结果 → 脱敏 detail：只含规则/数值，无模型名/Key
func TestAnomalyDetail(t *testing.T) {
	hit := &AnomalyHit{Rule: AnomalyRuleSpendRate, Severity: 2, Reason: "短窗消费速率远超历史基线", Value: 10, Baseline: 0.01}
	b, err := json.Marshal(AnomalyDetail(hit))
	if err != nil {
		t.Fatalf("detail 不是合法 JSON：%v", err)
	}
	s := string(b)
	for _, want := range []string{"rule", "value", "baseline"} {
		if !strings.Contains(s, want) {
			t.Fatalf("detail 缺少字段 %q：%s", want, s)
		}
	}
	if strings.Contains(s, "sk-") {
		t.Fatalf("detail 不应含密钥：%s", s)
	}
	if AnomalyDetail(nil) != nil {
		t.Fatal("nil 命中不应产出 detail")
	}
}

// TestIsAnomalyHit 规则码判定与常量一致
func TestIsAnomalyHit(t *testing.T) {
	for _, r := range []string{AnomalyRuleSpendRate, AnomalyRuleDailySpike, AnomalyRuleUnitPrice, AnomalyRuleRequestBurst} {
		if !IsAnomalyHit(r) {
			t.Fatalf("IsAnomalyHit(%q) 应为 true", r)
		}
	}
	if IsAnomalyHit("no_such_rule") {
		t.Fatal("未知规则码不应判为异常消费")
	}
}

// 测试内指针构造（与包内 intPtr/durPtr/f64Ptr 同名会冲突，取短名）
func f(v float64) *float64              { return &v }
func i(v int) *int                      { return &v }
func du(v time.Duration) *time.Duration { return &v }
