// 熔断器三态状态机测试：失败率/连续失败、半开探测、手动恢复、分档与 Redis 降级。
package app

import (
	"testing"
	"time"
)

func circuitTestApp(t *testing.T) *App {
	t.Helper()
	pool, cleanup := testRedis(t)
	t.Cleanup(cleanup)
	return newTestApp(pool)
}

// TestCircuitFailRateOpens 窗口样本达 cb_min_requests 且失败率 ≥ 阈值 → open。
func TestCircuitFailRateOpens(t *testing.T) {
	a := circuitTestApp(t)
	id := 9101
	if !a.CircuitAllow("channel", id) {
		t.Fatal("closed 应放行")
	}
	// 先成功 5 次、再失败 5 次：样本 10、失败率 0.5、连续失败始终为 1 不触发连续阈值
	for i := 0; i < 5; i++ {
		a.CircuitRecordSuccess("channel", id)
	}
	for i := 0; i < 5; i++ {
		a.CircuitRecordFailure("channel", id, "500")
	}
	if got := a.CircuitStateOf("channel", id); got != cbStateOpen {
		t.Fatalf("失败率达标应 open，得到 %s", got)
	}
	if a.CircuitAllow("channel", id) {
		t.Fatal("open 未到期不应放行")
	}
}

// TestCircuitSampleBelowMinNoOpen 样本不足时失败率高也不打开。
func TestCircuitSampleBelowMinNoOpen(t *testing.T) {
	a := circuitTestApp(t)
	id := 9102
	a.CircuitRecordFailure("channel", id, "500")
	a.CircuitRecordSuccess("channel", id)
	a.CircuitRecordSuccess("channel", id)
	a.CircuitRecordSuccess("channel", id)
	if got := a.CircuitStateOf("channel", id); got != cbStateClosed {
		t.Fatalf("样本不足不应 open，得到 %s", got)
	}
}

// TestCircuitConsecutiveOpens 连续失败 5 次即使样本不足也 open。
func TestCircuitConsecutiveOpens(t *testing.T) {
	a := circuitTestApp(t)
	id := 9103
	for i := 0; i < 5; i++ {
		a.CircuitRecordFailure("account", id, "timeout")
	}
	if got := a.CircuitStateOf("account", id); got != cbStateOpen {
		t.Fatalf("连续 5 次失败应 open，得到 %s", got)
	}
}

// TestCircuitHalfOpenProbeOnlyOne 到期转半开，仅放行 cb_half_open_probes 个探测。
func TestCircuitHalfOpenProbeOnlyOne(t *testing.T) {
	a := circuitTestApp(t)
	id := 9104
	for i := 0; i < 5; i++ {
		a.CircuitRecordFailure("channel", id, "500")
	}
	// 把 open_until 改到过去，模拟到期
	st, ok := a.cbLoad("channel", id)
	if !ok || st.State != cbStateOpen {
		t.Fatalf("前置状态应为 open，实际 ok=%v state=%s", ok, st.State)
	}
	st.OpenUntil = time.Now().Unix() - 1
	a.cbSave("channel", id, st)

	if a.CircuitStateOf("channel", id) != cbStateHalfOpen {
		t.Fatal("open 到期应显示 half_open")
	}
	if !a.CircuitAllow("channel", id) {
		t.Fatal("半开首个探测应放行")
	}
	if a.CircuitAllow("channel", id) {
		t.Fatal("探测名额用完后第二个请求不应放行")
	}
	if got := a.CircuitStateOf("channel", id); got != cbStateHalfOpen {
		t.Fatalf("探测中状态应保持 half_open，得到 %s", got)
	}
}

// TestCircuitHalfOpenSuccessCloses 半开探测成功 → closed 并清计数。
func TestCircuitHalfOpenSuccessCloses(t *testing.T) {
	a := circuitTestApp(t)
	id := 9105
	for i := 0; i < 5; i++ {
		a.CircuitRecordFailure("channel", id, "500")
	}
	st, _ := a.cbLoad("channel", id)
	st.OpenUntil = time.Now().Unix() - 1
	a.cbSave("channel", id, st)
	if !a.CircuitAllow("channel", id) {
		t.Fatal("半开探测应放行")
	}
	a.CircuitRecordSuccess("channel", id)
	if got := a.CircuitStateOf("channel", id); got != cbStateClosed {
		t.Fatalf("半开成功应恢复 closed，得到 %s", got)
	}
	if !a.CircuitAllow("channel", id) {
		t.Fatal("恢复 closed 后应放行")
	}
}

// TestCircuitHalfOpenFailureDoublesBackoff 半开失败 → open 且退避时长翻倍。
func TestCircuitHalfOpenFailureDoublesBackoff(t *testing.T) {
	a := circuitTestApp(t)
	id := 9106
	for i := 0; i < 5; i++ {
		a.CircuitRecordFailure("channel", id, "500")
	}
	st, _ := a.cbLoad("channel", id)
	before := st.OpenUntil - st.OpenedAt // 第一次 open 的时长（默认 30s）
	st.OpenUntil = time.Now().Unix() - 1
	a.cbSave("channel", id, st)
	if !a.CircuitAllow("channel", id) {
		t.Fatal("半开探测应放行")
	}
	a.CircuitRecordFailure("channel", id, "500")
	after, _ := a.cbLoad("channel", id)
	if after.State != cbStateOpen {
		t.Fatalf("半开失败应重新 open，得到 %s", after.State)
	}
	if after.Backoff != 1 {
		t.Fatalf("半开失败退避档应 +1，得到 %d", after.Backoff)
	}
	if got := after.OpenUntil - after.OpenedAt; got != before*2 {
		t.Fatalf("退避时长应翻倍：before=%d after=%d", before, got)
	}
}

// TestCircuitManualReset 手动恢复强制 closed 且屏蔽随后单次失败。
func TestCircuitManualReset(t *testing.T) {
	a := circuitTestApp(t)
	id := 9107
	for i := 0; i < 5; i++ {
		a.CircuitRecordFailure("channel", id, "500")
	}
	if msg := a.CircuitManualReset("channel", id); msg != "" {
		t.Fatalf("手动恢复应成功，得到错误 %q", msg)
	}
	if got := a.CircuitStateOf("channel", id); got != cbStateClosed {
		t.Fatalf("手动恢复后应 closed，得到 %s", got)
	}
	if !a.CircuitAllow("channel", id) {
		t.Fatal("手动恢复后应放行")
	}
	st, _ := a.cbLoad("channel", id)
	if st.ManualOverride != 1 {
		t.Fatalf("应记录 manual_override=1，得到 %d", st.ManualOverride)
	}
	// 手动恢复后的第一次失败不应因历史计数立刻重新打开
	a.CircuitRecordFailure("channel", id, "500")
	if got := a.CircuitStateOf("channel", id); got != cbStateClosed {
		t.Fatalf("手动恢复清零后单次失败不应 open，得到 %s", got)
	}
}

// TestCircuitScopesIndependent 分档状态互相独立。
func TestCircuitScopesIndependent(t *testing.T) {
	a := circuitTestApp(t)
	id := 9108
	for i := 0; i < 5; i++ {
		a.CircuitRecordFailure("channel", id, "500")
	}
	if a.CircuitAllow("provider", id) != true {
		t.Fatal("渠道级 open 不应影响供应商级")
	}
	if a.CircuitAllow("account", id) != true {
		t.Fatal("渠道级 open 不应影响账号级")
	}
}

// TestCircuitRedisUnavailableDegradesClosed Redis 不可用（nil）时按 closed 放行、写操作静默。
func TestCircuitRedisUnavailableDegradesClosed(t *testing.T) {
	a := &App{}
	if !a.CircuitAllow("channel", 9109) {
		t.Fatal("Redis 不可用应按 closed 放行")
	}
	a.CircuitRecordFailure("channel", 9109, "500")
	a.CircuitRecordSuccess("channel", 9109)
	if got := a.CircuitStateOf("channel", 9109); got != cbStateClosed {
		t.Fatalf("Redis 不可用状态应为 closed，得到 %s", got)
	}
	if msg := a.CircuitManualReset("channel", 9109); msg == "" {
		t.Fatal("Redis 不可用应返回中文错误")
	}
	if msg := a.CircuitManualReset("bogus", 9109); msg == "" {
		t.Fatal("非法 scope 应返回中文错误")
	}
}

// TestCircuitStatusList 管理端列表脱敏且含状态字段。
func TestCircuitStatusList(t *testing.T) {
	a := circuitTestApp(t)
	for i := 0; i < 5; i++ {
		a.CircuitRecordFailure("provider", 9201, "502")
	}
	list := a.CircuitStatusList("provider")
	if len(list) != 1 {
		t.Fatalf("应有 1 条 provider 状态，得到 %d", len(list))
	}
	item := list[0]
	if item["scope"] != "provider" || item["target_id"] != 9201 || item["state"] != cbStateOpen {
		t.Fatalf("状态字段不符：%v", item)
	}
	for _, forbidden := range []string{"key", "secret", "token", "password", "credential"} {
		if _, ok := item[forbidden]; ok {
			t.Fatalf("列表不得包含敏感字段 %q", forbidden)
		}
	}
	if len(a.CircuitStatusList("bogus")) != 0 {
		t.Fatal("非法 scope 应返回空列表")
	}
}
