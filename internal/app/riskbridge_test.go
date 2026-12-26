// 阶段 7 T7.9/T7.10：app 层桥接测试（阈值读 settings、命中走 ApplyRiskActions）。
package app

import (
	"testing"
	"time"
)

// riskBridgeApp 最小 App（无 DB/Redis）：SettingGet 走缺省
func riskBridgeApp() *App { return &App{} }

func riskBridgeAt() time.Time {
	return time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
}

// TestRiskKeyLeakConfigDefaults 未配置时阈值 = 包默认（与 registry 默认一致）
func TestRiskKeyLeakConfigDefaults(t *testing.T) {
	a := riskBridgeApp()
	cfg := a.RiskKeyLeakConfig()
	if cfg.DistinctIPs == nil || *cfg.DistinctIPs != 3 {
		t.Fatalf("默认不同 IP 阈值应为 3，实际 %+v", cfg.DistinctIPs)
	}
	if cfg.DistinctUAs == nil || *cfg.DistinctUAs != 4 {
		t.Fatalf("默认不同 UA 阈值应为 4")
	}
	if cfg.BurstNewIPs == nil || *cfg.BurstNewIPs != 6 {
		t.Fatalf("默认新 IP 阈值应为 6")
	}
	if cfg.Window == nil || *cfg.Window != 5*time.Minute {
		t.Fatalf("默认窗口应为 5 分钟")
	}
}

// TestRiskAnomalyConfigDefaults 异常消费阈值默认值
func TestRiskAnomalyConfigDefaults(t *testing.T) {
	a := riskBridgeApp()
	cfg := a.RiskAnomalyConfig()
	if cfg.RateMultiplier == nil || *cfg.RateMultiplier != 5 {
		t.Fatalf("默认速率倍率应为 5，实际 %+v", cfg.RateMultiplier)
	}
	if cfg.DailyMultiplier == nil || *cfg.DailyMultiplier != 4 {
		t.Fatalf("默认单日倍率应为 4")
	}
	if cfg.UnitPriceMultiplier == nil || *cfg.UnitPriceMultiplier != 5 {
		t.Fatalf("默认单价倍率应为 5")
	}
}

// TestRiskWatchKeyLeakHit 多 IP 命中：RecordKeyUse 返回 multi_ip hit
func TestRiskWatchKeyLeakHit(t *testing.T) {
	ResetRiskWatch()
	defer ResetRiskWatch()
	a := riskBridgeApp()
	base := riskBridgeAt()
	h1 := a.RecordKeyUse(901, 1, "198.51.100.7", "cli/1", base)
	if h1 != nil {
		t.Fatalf("第一个 IP 不应命中：%+v", h1)
	}
	h2 := a.RecordKeyUse(901, 1, "203.0.113.8", "cli/1", base.Add(time.Second))
	if h2 != nil {
		t.Fatalf("第二个 IP 不应命中：%+v", h2)
	}
	h3 := a.RecordKeyUse(901, 1, "192.0.2.9", "cli/1", base.Add(2*time.Second))
	if h3 == nil {
		t.Fatal("第三个不同 IP 应命中 multi_ip")
	}
	if h3.Rule != "multi_ip" || h3.Severity != 3 {
		t.Fatalf("命中的规则/严重度不对：%+v", h3)
	}
}

// TestRiskWatchKeyLeakNoFalsePositive 正常流量：同 IP 同 UA 高频不命中
func TestRiskWatchKeyLeakNoFalsePositive(t *testing.T) {
	ResetRiskWatch()
	defer ResetRiskWatch()
	a := riskBridgeApp()
	base := riskBridgeAt()
	for i := 0; i < 50; i++ {
		if h := a.RecordKeyUse(902, 1, "203.0.113.10", "okhttp/4.12", base.Add(time.Duration(i)*time.Second)); h != nil {
			t.Fatalf("同一 IP/UA 的正常流量不应命中（第 %d 次）：%+v", i, h)
		}
	}
}

// TestRiskWatchAlertCooldown 同 Key 命中后 10 分钟内不重复告警（事件不刷屏）
func TestRiskWatchAlertCooldown(t *testing.T) {
	ResetRiskWatch()
	defer ResetRiskWatch()
	a := riskBridgeApp()
	base := riskBridgeAt()
	for i := 0; i < 3; i++ {
		a.RecordKeyUse(903, 1, "198.51.100."+itoaBridge(i+1), "cli/1", base.Add(time.Duration(i)*time.Second))
	}
	// 第 4 个 IP 仍在冷却期内：仍返回 hit（判定结果），但不重复写事件
	h := a.RecordKeyUse(903, 1, "192.0.2.50", "cli/1", base.Add(10*time.Second))
	if h == nil {
		t.Fatal("冷却期内仍应返回判定命中")
	}
	// 冷却期（10 分钟）过后，窗口里旧的 3 个 IP 已过期，需要新的 3 个 IP 才会命中
	later := base.Add(11 * time.Minute)
	var got bool
	for i := 0; i < 3; i++ {
		if h2 := a.RecordKeyUse(903, 1, "192.0.2."+itoaBridge(60+i), "cli/1", later.Add(time.Duration(i)*time.Second)); h2 != nil {
			got = true
			if h2.Rule != "multi_ip" {
				t.Fatalf("冷却期后命中应为 multi_ip，实际 %+v", h2)
			}
		}
	}
	if !got {
		t.Fatal("冷却期过后窗口内再次凑齐多 IP 应命中")
	}
}

// TestRiskWatchSpendAnomaly 异常消费：短窗花费远超基线 → abnormal_spend hit
func TestRiskWatchSpendAnomaly(t *testing.T) {
	ResetRiskWatch()
	defer ResetRiskWatch()
	a := riskBridgeApp()
	base := riskBridgeAt()
	// 历史基线：2 天前喂 10 条小额样本（每次 0.01 元）——在 10 分钟窗口之外
	histAt := base.Add(-48 * time.Hour)
	for i := 0; i < 10; i++ {
		a.RecordSpend(904, 1, "gpt-4o", 0.01, histAt.Add(time.Duration(i)*time.Second))
	}
	// 本次窗口内：一次 1 元，远超基线（0.01/次）
	h := a.RecordSpend(904, 1, "gpt-4o", 1.0, base)
	if h == nil {
		t.Fatal("大额消费应命中异常消费规则")
	}
	if h.Rule != "spend_rate" {
		t.Fatalf("应命中 spend_rate，实际 %+v", h)
	}
}

// TestRiskWatchSpendNormalNoHit 正常消费（与基线一致）不命中
func TestRiskWatchSpendNormalNoHit(t *testing.T) {
	ResetRiskWatch()
	defer ResetRiskWatch()
	a := riskBridgeApp()
	base := riskBridgeAt()
	// 历史基线（2 天前）
	histAt := base.Add(-48 * time.Hour)
	for i := 0; i < 10; i++ {
		a.RecordSpend(905, 1, "gpt-4o", 0.01, histAt.Add(time.Duration(i)*time.Second))
	}
	// 当前窗口内同样每次 0.01 → 与基线一致，不命中
	for i := 0; i < 5; i++ {
		if h := a.RecordSpend(905, 1, "gpt-4o", 0.01, base.Add(time.Duration(i)*time.Second)); h != nil {
			t.Fatalf("与基线一致的消费不应命中（第 %d 次）：%+v", i, h)
		}
	}
}

// TestRiskWatchZeroKeyIDNoop 无效 KeyID 直接返回 nil（不建表项，防内存泄漏）
func TestRiskWatchZeroKeyIDNoop(t *testing.T) {
	ResetRiskWatch()
	defer ResetRiskWatch()
	a := riskBridgeApp()
	if h := a.RecordKeyUse(0, 0, "203.0.113.10", "cli/1", riskBridgeAt()); h != nil {
		t.Fatalf("keyID=0 不应命中：%+v", h)
	}
	if h := a.RecordSpend(-1, 0, "gpt-4o", 100, riskBridgeAt()); h != nil {
		t.Fatalf("keyID<0 不应命中：%+v", h)
	}
}

// itoaBridge 测试用数字转串
func itoaBridge(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoaBridge(n/10) + string(rune('0'+n%10))
}
