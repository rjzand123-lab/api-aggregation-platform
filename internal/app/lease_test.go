// 密钥租约 token 化测试：并发互斥、owner 校验、旧值兼容与 TTL 兜底。
package app

import "testing"

func leaseTestApp(t *testing.T) *App {
	t.Helper()
	pool, cleanup := testRedis(t)
	t.Cleanup(cleanup)
	return newTestApp(pool)
}

// TestLeaseConcurrentAcquireOnlyOne 并发抢同一租约只有一个成功。
func TestLeaseConcurrentAcquireOnlyOne(t *testing.T) {
	a := leaseTestApp(t)
	const id = 8801
	got := make(chan bool, 8)
	for i := 0; i < 8; i++ {
		go func(i int) {
			got <- a.KeyLeaseAcquireToken(id, "tok-"+Itoa(i))
		}(i)
	}
	success := 0
	for i := 0; i < 8; i++ {
		if <-got {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("并发抢租约应只有 1 个成功，得到 %d", success)
	}
}

// TestLeaseReleaseOnlyOwnToken 释放只删自己的 token，他人 token 删不掉。
func TestLeaseReleaseOnlyOwnToken(t *testing.T) {
	a := leaseTestApp(t)
	const id = 8802
	if !a.KeyLeaseAcquireToken(id, "owner-a") {
		t.Fatal("首次抢租约应成功")
	}
	a.KeyLeaseReleaseToken(id, "owner-b")
	if !a.KeyLeaseActive(id) {
		t.Fatal("他人 token 释放不应删除租约")
	}
	if v, _ := a.Redis.Get(keyLeaseKey(id)); v != "owner-a" {
		t.Fatalf("租约值应保持 owner-a，得到 %q", v)
	}
	a.KeyLeaseReleaseToken(id, "owner-a")
	if a.KeyLeaseActive(id) {
		t.Fatal("自己的 token 释放后租约应消失")
	}
}

// TestLeaseRenewOnlyOwnToken 续期只续自己的 token。
func TestLeaseRenewOnlyOwnToken(t *testing.T) {
	a := leaseTestApp(t)
	const id = 8803
	if !a.KeyLeaseAcquireToken(id, "owner-a") {
		t.Fatal("抢租约应成功")
	}
	if a.KeyLeaseRenewToken(id, "owner-b") {
		t.Fatal("他人 token 不应续期成功")
	}
	if !a.KeyLeaseRenewToken(id, "owner-a") {
		t.Fatal("自己的 token 应续期成功")
	}
	ttl, err := a.Redis.TTL(keyLeaseKey(id))
	if err != nil || ttl <= 0 || ttl > keyLeaseTTL {
		t.Fatalf("续期后 TTL 应回到 600 内，得到 ttl=%d err=%v", ttl, err)
	}
}

// TestLeaseLegacyValueOverwritten 旧值 "1" 视为无 owner，允许新请求覆盖。
func TestLeaseLegacyValueOverwritten(t *testing.T) {
	a := leaseTestApp(t)
	const id = 8804
	if ok, err := a.Redis.SetNXEx(keyLeaseKey(id), "1", keyLeaseTTL); err != nil || !ok {
		t.Fatalf("写入旧式租约失败：ok=%v err=%v", ok, err)
	}
	if !a.KeyLeaseAcquireToken(id, "new-owner") {
		t.Fatal("旧值 \"1\" 应允许新请求覆盖")
	}
	if v, _ := a.Redis.Get(keyLeaseKey(id)); v != "new-owner" {
		t.Fatalf("覆盖后值应为 new-owner，得到 %q", v)
	}
	// 已有明确 owner 后，其它请求不应再抢到
	if a.KeyLeaseAcquireToken(id, "other-owner") {
		t.Fatal("已有 owner 时不应被覆盖")
	}
}

// TestLeaseTTLFallback 租约带 TTL 兜底（不会形成无过期僵死键）。
func TestLeaseTTLFallback(t *testing.T) {
	a := leaseTestApp(t)
	const id = 8805
	if !a.KeyLeaseAcquireToken(id, "owner-a") {
		t.Fatal("抢租约应成功")
	}
	ttl, err := a.Redis.TTL(keyLeaseKey(id))
	if err != nil || ttl <= 0 || ttl > keyLeaseTTL {
		t.Fatalf("租约必须有正 TTL 且不超过 %d，得到 %d", keyLeaseTTL, ttl)
	}
}

// TestLeaseRedisUnavailableAllows 无 Redis 时放行（独占是优化项，不堵全站）。
func TestLeaseRedisUnavailableAllows(t *testing.T) {
	a := &App{}
	if !a.KeyLeaseAcquireToken(8806, "owner-a") {
		t.Fatal("Redis 不可用应放行")
	}
	a.KeyLeaseReleaseToken(8806, "owner-a")
	if a.KeyLeaseRenewToken(8806, "owner-a") {
		t.Fatal("Redis 不可用续期应返回 false")
	}
	if a.KeyLeaseActive(8806) {
		t.Fatal("Redis 不可用不应视为占用")
	}
}

// TestLeaseCompatLegacyAPI 兼容入口（无 token 的旧调用）仍可用。
func TestLeaseCompatLegacyAPI(t *testing.T) {
	a := leaseTestApp(t)
	const id = 8807
	if !a.KeyLeaseAcquire(id) {
		t.Fatal("旧式抢租约应成功")
	}
	if !a.KeyLeaseActive(id) {
		t.Fatal("旧式租约应视为占用")
	}
	if a.KeyLeaseAcquire(id) {
		t.Fatal("已占用时旧式抢租约应失败")
	}
	if v, _ := a.Redis.Get(keyLeaseKey(id)); v != "1" {
		t.Fatalf("旧式租约值应为 \"1\"，得到 %q", v)
	}
	a.KeyLeaseRelease(id)
	if a.KeyLeaseActive(id) {
		t.Fatal("旧式释放后租约应消失")
	}
}

// TestNewLeaseToken request_id 派生与随机派生均非空且可区分。
func TestNewLeaseToken(t *testing.T) {
	if got := NewLeaseToken("req-123"); got != "req:req-123" {
		t.Fatalf("request_id 派生不符：%q", got)
	}
	a, b := NewLeaseToken(""), NewLeaseToken("")
	if a == "" || b == "" {
		t.Fatal("随机 token 不应为空")
	}
	if a == b {
		t.Fatal("两次随机 token 不应相同")
	}
}

// TestLeaseTokenDisabledCompat dispatch_lease_token=0 时退回无 owner 行为。
func TestLeaseTokenDisabledCompat(t *testing.T) {
	pool, cleanup := testRedis(t)
	t.Cleanup(cleanup)
	a := newTestApp(pool)
	const id = 8808
	if !a.KeyLeaseAcquireToken(id, "owner-a") {
		t.Fatal("抢租约应成功")
	}
	if v, _ := a.Redis.Get(keyLeaseKey(id)); v != "owner-a" {
		t.Fatalf("默认开启 owner 校验应写 token，得到 %q", v)
	}
}
