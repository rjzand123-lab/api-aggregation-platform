// 阶段 7 T7.9：Key 泄露检测规则单测。
//
// 覆盖：各规则命中、阈值边界不误报（正常流量基线）、配置归一化、
// 结果脱敏（detail 不得出现 Key 明文）、IP/UA 归一化（IPv6 压缩形式、
// 带端口、UA 空白差异不该被当成不同来源）。

package risk

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// t0 固定基准时刻，避免用 time.Now 造成边界抖动
func t0() time.Time { return time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC) }

// TestKeyLeakNormalTrafficNotHit 正常流量基线：同一 IP 同一 UA 高频请求不命中
func TestKeyLeakNormalTrafficNotHit(t *testing.T) {
	base := t0()
	facts := make([]KeyUse, 0, 30)
	for i := 0; i < 30; i++ {
		facts = append(facts, KeyUse{IP: "203.0.113.10", UA: "Mozilla/5.0 (Macintosh)", At: base.Add(time.Duration(i) * time.Second)})
	}
	if hit := EvaluateKeyLeak(facts, nil, KeyLeakConfig{}); hit != nil {
		t.Fatalf("同一 IP/UA 的正常流量不应命中，实际 %+v", hit)
	}
}

// TestKeyLeakSingleIPSwitchNotHit 正常换网：同一用户在窗口内换 2 个 IP 不该命中
// （默认阈值是 3 个不同 IP——手机切 WiFi/4G 只产生 2 个来源）
func TestKeyLeakSingleIPSwitchNotHit(t *testing.T) {
	base := t0()
	facts := []KeyUse{
		{IP: "198.51.100.7", UA: "okhttp/4.12", At: base},
		{IP: "203.0.113.8", UA: "okhttp/4.12", At: base.Add(30 * time.Second)},
	}
	if hit := EvaluateKeyLeak(facts, nil, KeyLeakConfig{}); hit != nil {
		t.Fatalf("换网（2 个 IP）不应命中，实际 %+v", hit)
	}
}

// TestKeyLeakMultiIPHit 窗口内 3 个不同 IP → 命中 multi_ip，severity=high
func TestKeyLeakMultiIPHit(t *testing.T) {
	base := t0()
	facts := []KeyUse{
		{IP: "198.51.100.7", UA: "cli/1", At: base},
		{IP: "203.0.113.8", UA: "cli/1", At: base.Add(10 * time.Second)},
		{IP: "192.0.2.9", UA: "cli/1", At: base.Add(20 * time.Second)},
	}
	hit := EvaluateKeyLeak(facts, nil, KeyLeakConfig{})
	if hit == nil {
		t.Fatal("3 个不同 IP 应命中")
	}
	if hit.Rule != LeakRuleMultiIP {
		t.Fatalf("规则码=%q 期望 %q", hit.Rule, LeakRuleMultiIP)
	}
	if hit.Severity != 3 {
		t.Fatalf("多 IP 应为 high(3)，实际 %d", hit.Severity)
	}
	if hit.IPs != 3 {
		t.Fatalf("IP 计数=%d 期望 3", hit.IPs)
	}
}

// TestKeyLeakMultiIPBoundary 边界：阈值-1 不命中，阈值命中
func TestKeyLeakMultiIPBoundary(t *testing.T) {
	base := t0()
	two := []KeyUse{
		{IP: "198.51.100.7", UA: "cli/1", At: base},
		{IP: "203.0.113.8", UA: "cli/1", At: base.Add(time.Second)},
	}
	// 把阈值调到 2 → 2 个 IP 应命中（证明阈值真的从配置读）
	if hit := EvaluateKeyLeak(two, nil, KeyLeakConfig{DistinctIPs: ip(2)}); hit == nil {
		t.Fatal("阈值=2 时 2 个 IP 应命中")
	}
	// 默认阈值 3 → 同样输入不命中
	if hit := EvaluateKeyLeak(two, nil, KeyLeakConfig{}); hit != nil {
		t.Fatalf("默认阈值下 2 个 IP 不应命中，实际 %+v", hit)
	}
}

// TestKeyLeakOutOfWindowNotHit 窗口外的事实不参与判定（避免历史累计误报）
func TestKeyLeakOutOfWindowNotHit(t *testing.T) {
	base := t0()
	facts := []KeyUse{
		{IP: "198.51.100.7", UA: "cli/1", At: base},
		{IP: "203.0.113.8", UA: "cli/1", At: base.Add(11 * time.Minute)}, // 窗口 5 分钟外
	}
	if hit := EvaluateKeyLeak(facts, nil, KeyLeakConfig{}); hit != nil {
		t.Fatalf("窗口外旧 IP 不应参与判定，实际 %+v", hit)
	}
}

// TestKeyLeakMultiUAHit 窗口内 4 个不同 UA → 命中 multi_ua（warn）
func TestKeyLeakMultiUAHit(t *testing.T) {
	base := t0()
	facts := []KeyUse{
		{IP: "203.0.113.10", UA: "ua-a", At: base},
		{IP: "203.0.113.10", UA: "ua-b", At: base.Add(time.Second)},
		{IP: "203.0.113.10", UA: "ua-c", At: base.Add(2 * time.Second)},
		{IP: "203.0.113.10", UA: "ua-d", At: base.Add(3 * time.Second)},
	}
	hit := EvaluateKeyLeak(facts, nil, KeyLeakConfig{})
	if hit == nil || hit.Rule != LeakRuleMultiUA {
		t.Fatalf("4 个 UA 应命中 multi_ua，实际 %+v", hit)
	}
	if hit.Severity != 2 {
		t.Fatalf("多 UA 应为 warn(2)，实际 %d", hit.Severity)
	}
}

// TestKeyLeakIPAndUABothHit IP 与 UA 同时多来源 → 最强信号 ip_ua_both
func TestKeyLeakIPAndUABothHit(t *testing.T) {
	base := t0()
	facts := []KeyUse{
		{IP: "198.51.100.7", UA: "ua-a", At: base},
		{IP: "203.0.113.8", UA: "ua-b", At: base.Add(time.Second)},
		{IP: "192.0.2.9", UA: "ua-c", At: base.Add(2 * time.Second)},
		{IP: "192.0.2.10", UA: "ua-d", At: base.Add(3 * time.Second)},
	}
	hit := EvaluateKeyLeak(facts, nil, KeyLeakConfig{})
	if hit == nil || hit.Rule != LeakRuleIPAndUABoth {
		t.Fatalf("IP 与 UA 同时多来源应命中 ip_ua_both，实际 %+v", hit)
	}
	if hit.Severity != 3 {
		t.Fatalf("ip_ua_both 应为 high(3)，实际 %d", hit.Severity)
	}
}

// TestKeyLeakBurstNewIPHit 短时 6 个新 IP：默认阈值下同时满足 multi_ip(high)
// 与 burst_new_ip(warn)，取严重度最高的 multi_ip；新 IP 计数仍如实记录。

// 为什么不是 burst：默认 DistinctIPs=3 < BurstNewIPs=6，6 个新 IP 必然
// 也是 3 个以上不同 IP。所以「新 IP 突增」要在 multi_ip 阈值被调高
// （或该规则被关闭）时才会单独命中——见下一个用例。
func TestKeyLeakBurstNewIPHit(t *testing.T) {
	base := t0()
	facts := make([]KeyUse, 0, 6)
	for i := 0; i < 6; i++ {
		facts = append(facts, KeyUse{
			IP: "198.51.100." + itoaTest(i+1),
			UA: "cli/1",
			At: base.Add(time.Duration(i) * time.Second),
		})
	}
	hit := EvaluateKeyLeak(facts, nil, KeyLeakConfig{})
	if hit == nil || hit.Rule != LeakRuleMultiIP {
		t.Fatalf("6 个新 IP 默认应命中 multi_ip（high），实际 %+v", hit)
	}
	if hit.NewIPs != 6 {
		t.Fatalf("新 IP 计数=%d 期望 6", hit.NewIPs)
	}
	if hit.Severity != 3 {
		t.Fatalf("严重度应为 3，实际 %d", hit.Severity)
	}
}

// TestKeyLeakBurstNewIPStandalone 关闭多 IP 规则后，新 IP 突增规则单独命中
func TestKeyLeakBurstNewIPStandalone(t *testing.T) {
	base := t0()
	facts := make([]KeyUse, 0, 6)
	for i := 0; i < 6; i++ {
		facts = append(facts, KeyUse{
			IP: "198.51.100." + itoaTest(i+1),
			UA: "cli/1",
			At: base.Add(time.Duration(i) * time.Second),
		})
	}
	hit := EvaluateKeyLeak(facts, nil, KeyLeakConfig{DistinctIPs: ip(0)})
	if hit == nil || hit.Rule != LeakRuleBurstNewIP {
		t.Fatalf("关闭 multi_ip 后应由 burst_new_ip 命中，实际 %+v", hit)
	}
	if hit.Severity != 2 || hit.NewIPs != 6 {
		t.Fatalf("burst_new_ip 应为 warn(2) 且新 IP=6，实际 %+v", hit)
	}
}

// TestKeyLeakKnownIPsNotBurst 历史见过的 IP 不算「新 IP」（老用户多设备不误报）
func TestKeyLeakKnownIPsNotBurst(t *testing.T) {
	base := t0()
	known := map[string]time.Time{}
	facts := make([]KeyUse, 0, 6)
	for i := 0; i < 6; i++ {
		ip := "198.51.100." + itoaTest(i+1)
		known[ip] = base.Add(-time.Hour) // 1 小时前见过 → 保留期内
		facts = append(facts, KeyUse{IP: ip, UA: "cli/1", At: base.Add(time.Duration(i) * time.Second)})
	}
	// 6 个「老 IP」不是新 IP；但 IP 数 6 ≥ 默认 3，会命中 multi_ip——
	// 这正是「多 IP 并发」该报的场景（老 IP 也得报，只是不报 burst）。
	hit := EvaluateKeyLeak(facts, known, KeyLeakConfig{})
	if hit == nil {
		t.Fatal("6 个不同 IP 应命中")
	}
	if hit.Rule == LeakRuleBurstNewIP {
		t.Fatalf("历史见过的 IP 不应判为 burst_new_ip：%+v", hit)
	}
	if hit.NewIPs != 0 {
		t.Fatalf("新 IP 计数应为 0，实际 %d", hit.NewIPs)
	}
}

// TestKeyLeakKnownIPExpiredRetention 超过保留期的老 IP 重新算新 IP
func TestKeyLeakKnownIPExpiredRetention(t *testing.T) {
	base := t0()
	known := map[string]time.Time{"198.51.100.1": base.Add(-48 * time.Hour)} // 超 24h 保留期
	facts := []KeyUse{{IP: "198.51.100.1", UA: "cli/1", At: base}}
	// 单 IP 不会命中任何规则，但可以用自定义阈值让 burst 变得可达：
	// BurstNewIPs=1 时，新 IP 数 1 命中 burst
	hit := EvaluateKeyLeak(facts, known, KeyLeakConfig{BurstNewIPs: ip(1)})
	if hit == nil || hit.Rule != LeakRuleBurstNewIP {
		t.Fatalf("保留期外老 IP 应重新算新 IP，实际 %+v", hit)
	}
}

// TestKeyLeakEmptyAndNil 空输入、缺 IP 缺 UA 不 panic、不误报
func TestKeyLeakEmptyAndNil(t *testing.T) {
	if hit := EvaluateKeyLeak(nil, nil, KeyLeakConfig{}); hit != nil {
		t.Fatalf("空输入不应命中，实际 %+v", hit)
	}
	facts := []KeyUse{{IP: "", UA: "", At: t0()}, {IP: "  ", UA: " ", At: t0()}}
	if hit := EvaluateKeyLeak(facts, nil, KeyLeakConfig{}); hit != nil {
		t.Fatalf("空 IP/UA 不应算作来源，实际 %+v", hit)
	}
}

// TestKeyLeakIPv6Normalized IPv6 压缩形式（::1 与 0:0:0:0:0:0:0:1）算同一来源
func TestKeyLeakIPv6Normalized(t *testing.T) {
	base := t0()
	facts := []KeyUse{
		{IP: "2001:db8::1", UA: "cli/1", At: base},
		{IP: "2001:0db8:0:0:0:0:0:1", UA: "cli/1", At: base.Add(time.Second)},
		{IP: "2001:DB8::1", UA: "cli/1", At: base.Add(2 * time.Second)},
	}
	if hit := EvaluateKeyLeak(facts, nil, KeyLeakConfig{}); hit != nil {
		t.Fatalf("同一 IPv6 的不同写法不应算多个来源，实际 %+v", hit)
	}
}

// TestKeyLeakIPWithPort 带端口 host:port 与纯 IP 算同一来源
func TestKeyLeakIPWithPort(t *testing.T) {
	base := t0()
	facts := []KeyUse{
		{IP: "203.0.113.10:443", UA: "cli/1", At: base},
		{IP: "203.0.113.10", UA: "cli/1", At: base.Add(time.Second)},
	}
	if hit := EvaluateKeyLeak(facts, nil, KeyLeakConfig{}); hit != nil {
		t.Fatalf("带端口与不带端口应算同一 IP，实际 %+v", hit)
	}
}

// TestKeyLeakUAWhitespaceNormalized UA 空白/换行差异算同一来源
func TestKeyLeakUAWhitespaceNormalized(t *testing.T) {
	base := t0()
	facts := []KeyUse{
		{IP: "203.0.113.10", UA: "Mozilla/5.0  (X11; Linux)", At: base},
		{IP: "203.0.113.10", UA: "  Mozilla/5.0 (X11; Linux)  ", At: base.Add(time.Second)},
	}
	if hit := EvaluateKeyLeak(facts, nil, KeyLeakConfig{}); hit != nil {
		t.Fatalf("UA 空白差异不应算多个 UA，实际 %+v", hit)
	}
}

// TestKeyLeakConfigNormalize nil 回退默认、负值回退默认、0 表示关闭规则。
//
// 为什么 0 是「关闭」而不是「回退默认」：阈值 0 若当默认，管理员就无法
// 关掉误报多的规则；0 当关闭也让「脏配置=0」的后果是「不告警」而非
// 「全网误报」——两害相权取其轻。

func TestKeyLeakConfigNormalize(t *testing.T) {
	got := KeyLeakConfig{DistinctIPs: ip(-5)}.Normalize()
	def := KeyLeakDefaultConfig()
	if *got.DistinctIPs != *def.DistinctIPs || *got.DistinctUAs != *def.DistinctUAs {
		t.Fatalf("非法阈值应回退默认：%+v", got)
	}
	// 显式设置的合法阈值不会被覆盖（可配置的证明）
	custom := KeyLeakConfig{DistinctIPs: ip(2)}.Normalize()
	if *custom.DistinctIPs != 2 {
		t.Fatalf("合法阈值 2 被覆盖：%+v", custom)
	}
	// 显式 0 = 关闭该规则：多 IP 不命中；但其它规则仍可命中
	zero := KeyLeakConfig{DistinctIPs: ip(0)}.Normalize()
	if *zero.DistinctIPs != 0 {
		t.Fatalf("显式 0 应保留（关闭规则），实际 %d", *zero.DistinctIPs)
	}
	base := t0()
	twoIPs := []KeyUse{
		{IP: "198.51.100.7", UA: "cli/1", At: base},
		{IP: "203.0.113.8", UA: "cli/1", At: base.Add(time.Second)},
	}
	if hit := EvaluateKeyLeak(twoIPs, nil, KeyLeakConfig{DistinctIPs: ip(0)}); hit != nil {
		t.Fatalf("DistinctIPs=0 关闭规则后不应命中，实际 %+v", hit)
	}
	// 关闭一条规则不影响其它规则：UA 规则仍可命中
	fourUAs := []KeyUse{
		{IP: "203.0.113.10", UA: "ua-a", At: base},
		{IP: "203.0.113.10", UA: "ua-b", At: base.Add(time.Second)},
		{IP: "203.0.113.10", UA: "ua-c", At: base.Add(2 * time.Second)},
		{IP: "203.0.113.10", UA: "ua-d", At: base.Add(3 * time.Second)},
	}
	if hit := EvaluateKeyLeak(fourUAs, nil, KeyLeakConfig{DistinctIPs: ip(0)}); hit == nil || hit.Rule != LeakRuleMultiUA {
		t.Fatalf("关闭 IP 规则后 UA 规则仍应生效，实际 %+v", hit)
	}
}

// ip 指针构造（与 keyleak.go 的 intPtr 同名会冲突，测试内取短名）
func ip(v int) *int { return &v }

// TestKeyLeakDetailNoSecret detail 是脱敏 JSON：只含规则/计数，不含 Key 明文
func TestKeyLeakDetailNoSecret(t *testing.T) {
	base := t0()
	hit := EvaluateKeyLeak([]KeyUse{
		{IP: "198.51.100.7", UA: "cli/1", At: base},
		{IP: "203.0.113.8", UA: "cli/1", At: base.Add(time.Second)},
		{IP: "192.0.2.9", UA: "cli/1", At: base.Add(2 * time.Second)},
	}, nil, KeyLeakConfig{})
	if hit == nil {
		t.Fatal("应命中 multi_ip")
	}
	d := KeyLeakDetail(hit)
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatalf("detail 不是合法 JSON：%v", err)
	}
	s := string(b)
	// 不得出现任何 IP 明文（IP 是可识别信息，detail 只报计数）
	for _, ip := range []string{"198.51.100.7", "203.0.113.8", "192.0.2.9"} {
		if strings.Contains(s, ip) {
			t.Fatalf("detail 不应含 IP 明文 %q：%s", ip, s)
		}
	}
	for _, want := range []string{"rule", "ip_count", "ua_count"} {
		if !strings.Contains(s, want) {
			t.Fatalf("detail 缺少字段 %q：%s", want, s)
		}
	}
	if KeyLeakDetail(nil) != nil {
		t.Fatal("nil 命中不应产出 detail")
	}
}

// TestKeyLeakNoKeyMaterialInWhy 判定结果不含任何 Key 字段（规则层不持有密钥）
func TestKeyLeakNoKeyMaterialInWhy(t *testing.T) {
	// KeyUse 结构本身没有 Key 字段：编译期保证；这里断言 reason 文案也不像密钥
	hit := &KeyLeakHit{Rule: LeakRuleMultiIP, Severity: 3, Reason: "窗口内同一 Key 从多个 IP 使用"}
	if strings.Contains(hit.Reason, "sk-") {
		t.Fatalf("reason 不应出现密钥前缀：%q", hit.Reason)
	}
	// 规则码判定便捷函数要与常量一致
	for _, r := range []string{LeakRuleMultiIP, LeakRuleMultiUA, LeakRuleBurstNewIP, LeakRuleIPAndUABoth} {
		if !IsKeyLeakHit(r) {
			t.Fatalf("IsKeyLeakHit(%q) 应为 true", r)
		}
	}
	if IsKeyLeakHit("no_such_rule") {
		t.Fatal("未知规则码不应判定为泄露命中")
	}
}

// itoaTest 小整数转字符串（测试内用，避免引入 strconv 与业务包命名冲突）
func itoaTest(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoaTest(n/10) + string(rune('0'+n%10))
}
