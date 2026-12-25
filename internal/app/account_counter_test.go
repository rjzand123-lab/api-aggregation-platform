// 账号/渠道计数测试：并发增减平衡、owner 校验、RPM/TPM 窗口与 Redis 降级。
package app

import "testing"

func counterTestApp(t *testing.T) *App {
	t.Helper()
	pool, cleanup := testRedis(t)
	t.Cleanup(cleanup)
	return newTestApp(pool)
}

// TestAccountConcurrencyTryRelease 占用与释放后计数归零（owner 一致）。
func TestAccountConcurrencyTryRelease(t *testing.T) {
	a := counterTestApp(t)
	const id = 7701
	if !a.AccountConcurrencyTry(id, "tok-a") {
		t.Fatal("占位应成功")
	}
	if got := a.AccountConcurrencyCurrent(id); got != 1 {
		t.Fatalf("占用后并发应为 1，得到 %d", got)
	}
	a.AccountConcurrencyRelease(id, "tok-a")
	if got := a.AccountConcurrencyCurrent(id); got != 0 {
		t.Fatalf("释放后并发应为 0，得到 %d", got)
	}
}

// TestAccountConcurrencyReleaseWrongOwner 非 owner 释放不误减。
func TestAccountConcurrencyReleaseWrongOwner(t *testing.T) {
	a := counterTestApp(t)
	const id = 7702
	a.AccountConcurrencyTry(id, "tok-a")
	a.AccountConcurrencyRelease(id, "tok-b")
	if got := a.AccountConcurrencyCurrent(id); got != 1 {
		t.Fatalf("非 owner 释放不应减计数，得到 %d", got)
	}
	// owner 释放两次：第二次不误减到负数
	a.AccountConcurrencyRelease(id, "tok-a")
	if got := a.AccountConcurrencyCurrent(id); got != 0 {
		t.Fatalf("释放后应为 0，得到 %d", got)
	}
}

// TestAccountConcurrencyAcquireLimit 达上限时拒绝占用且不误增计数。
func TestAccountConcurrencyAcquireLimit(t *testing.T) {
	a := counterTestApp(t)
	const id = 7703
	limit := 2
	if !a.AccountConcurrencyAcquire(id, &limit, "tok-1") {
		t.Fatal("第 1 个占用应成功")
	}
	if !a.AccountConcurrencyAcquire(id, &limit, "tok-2") {
		t.Fatal("第 2 个占用应成功")
	}
	if a.AccountConcurrencyAcquire(id, &limit, "tok-3") {
		t.Fatal("超过上限第 3 个应被拒绝")
	}
	if got := a.AccountConcurrencyCurrent(id); got != 2 {
		t.Fatalf("被拒绝不应增加计数，得到 %d", got)
	}
	a.AccountConcurrencyRelease(id, "tok-1")
	a.AccountConcurrencyRelease(id, "tok-2")
}

// TestAccountConcurrencyNilLimitUnlimited limit 为 nil/<=0 视为不限。
func TestAccountConcurrencyNilLimitUnlimited(t *testing.T) {
	a := counterTestApp(t)
	const id = 7704
	for i := 0; i < 3; i++ {
		if !a.AccountConcurrencyAcquire(id, nil, "tok-"+Itoa(i)) {
			t.Fatalf("不限时第 %d 个占用应成功", i+1)
		}
	}
	zero := 0
	if !a.AccountConcurrencyAcquire(id, &zero, "tok-z") {
		t.Fatal("limit=0 应视为不限")
	}
	for i := 0; i < 3; i++ {
		a.AccountConcurrencyRelease(id, "tok-"+Itoa(i))
	}
	a.AccountConcurrencyRelease(id, "tok-z")
}

// TestAccountRPMHit RPM 达上限后返回 true 且不再累加。
func TestAccountRPMHit(t *testing.T) {
	a := counterTestApp(t)
	const id = 7705
	limit := 2
	if a.AccountRPMHit(id, &limit) {
		t.Fatal("第 1 次命中不应超限")
	}
	if a.AccountRPMHit(id, &limit) {
		t.Fatal("第 2 次命中不应超限")
	}
	if !a.AccountRPMHit(id, &limit) {
		t.Fatal("第 3 次命中应超限")
	}
	if got := a.AccountRPMCurrent(id); got != 2 {
		t.Fatalf("超限后不再累加，计数应保持 2，得到 %d", got)
	}
	if a.AccountRPMHit(id, nil) {
		t.Fatal("limit=nil 应视为不限，返回 false")
	}
}

// TestAccountTPMAddAndAllowed TPM 累加与只读判定。
func TestAccountTPMAddAndAllowed(t *testing.T) {
	a := counterTestApp(t)
	const id = 7706
	limit := 100
	if !a.AccountTPMAllowed(id, &limit) {
		t.Fatal("初始未消耗应允许")
	}
	a.AccountTPMAdd(id, 40, &limit)
	if got := a.AccountTPMCurrent(id); got != 40 {
		t.Fatalf("TPM 累加应为 40，得到 %d", got)
	}
	if !a.AccountTPMAllowed(id, &limit) {
		t.Fatal("消耗 40 < 100 应仍允许")
	}
	a.AccountTPMAdd(id, 70, &limit)
	if a.AccountTPMAllowed(id, &limit) {
		t.Fatal("消耗 110 >= 100 应不允许")
	}
	if !a.AccountTPMAllowed(id, nil) {
		t.Fatal("limit=nil 应视为不限，返回 true")
	}
}

// TestChannelConcurrencyAcquireRelease 渠道并发上限与 owner 释放。
func TestChannelConcurrencyAcquireRelease(t *testing.T) {
	a := counterTestApp(t)
	const ch = 7710
	if !a.ChannelConcurrencyAcquire(ch, 2, "tok-1") {
		t.Fatal("第 1 个占用应成功")
	}
	if !a.ChannelConcurrencyAcquire(ch, 2, "tok-2") {
		t.Fatal("第 2 个占用应成功")
	}
	if a.ChannelConcurrencyAcquire(ch, 2, "tok-3") {
		t.Fatal("超过渠道上限应拒绝")
	}
	a.ChannelConcurrencyRelease(ch, "tok-wrong")
	if a.ChannelConcurrencyAcquire(ch, 2, "tok-4") {
		t.Fatal("非 owner 释放不应减少名额，第 3 个仍应被拒绝")
	}
	a.ChannelConcurrencyRelease(ch, "tok-1")
	a.ChannelConcurrencyRelease(ch, "tok-2")
	if !a.ChannelConcurrencyAcquire(ch, 2, "tok-4") {
		t.Fatal("owner 释放后应可再占用")
	}
	a.ChannelConcurrencyRelease(ch, "tok-4")
	if a.ChannelConcurrencyAcquire(ch, 0, "tok-5") != true {
		t.Fatal("limit<=0 应视为不限返回 true")
	}
}

// TestCounterRedisUnavailableAllows Redis 不可用时一律放行、读返回 0。
func TestCounterRedisUnavailableAllows(t *testing.T) {
	a := &App{}
	limit := 1
	if !a.AccountConcurrencyTry(7711, "tok") {
		t.Fatal("Redis 不可用占用应放行")
	}
	if !a.AccountConcurrencyAcquire(7711, &limit, "tok") {
		t.Fatal("Redis 不可用带限占用应放行")
	}
	a.AccountConcurrencyRelease(7711, "tok")
	if got := a.AccountConcurrencyCurrent(7711); got != 0 {
		t.Fatalf("Redis 不可用当前并发应返回 0，得到 %d", got)
	}
	if a.AccountRPMHit(7711, &limit) {
		t.Fatal("Redis 不可用 RPM 应返回未超限 false")
	}
	a.AccountTPMAdd(7711, 100, &limit)
	if !a.AccountTPMAllowed(7711, &limit) {
		t.Fatal("Redis 不可用 TPM 应允许")
	}
	if a.AccountTPMCurrent(7711) != 0 || a.AccountRPMCurrent(7711) != 0 {
		t.Fatal("Redis 不可用 RPM/TPM 计数应返回 0")
	}
	if !a.ChannelConcurrencyAcquire(7712, 1, "tok") {
		t.Fatal("Redis 不可用渠道并发应放行")
	}
	a.ChannelConcurrencyRelease(7712, "tok")
}
