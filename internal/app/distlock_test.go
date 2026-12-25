// 分布式锁测试：互斥、释放校验 owner、续期与 Redis 不可用退化。
package app

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func distLockTestApp(t *testing.T) *App {
	t.Helper()
	pool, cleanup := testRedis(t)
	t.Cleanup(cleanup)
	return newTestApp(pool)
}

// TestDistLockMutualExclusion 同一任务键同一时刻只有一个持有者。
func TestDistLockMutualExclusion(t *testing.T) {
	a := distLockTestApp(t)
	const name = "dl_mutex"
	tok1, ok1 := a.DistLockAcquire(name, 30)
	if !ok1 || tok1 == "" {
		t.Fatal("首次获取锁应成功")
	}
	if _, ok := a.DistLockAcquire(name, 30); ok {
		t.Fatal("已被持有不应再次获取成功")
	}
	if msg := a.DistLockRelease(name, tok1); msg != "" {
		t.Fatalf("持有者释放应成功，得到 %q", msg)
	}
	tok2, ok := a.DistLockAcquire(name, 30)
	if !ok || tok2 == "" {
		t.Fatal("释放后应可重新获取")
	}
	a.DistLockRelease(name, tok2)
}

// TestDistLockReleaseOnlyOwner 非持有者 token 不能释放锁。
func TestDistLockReleaseOnlyOwner(t *testing.T) {
	a := distLockTestApp(t)
	const name = "dl_owner"
	tok, ok := a.DistLockAcquire(name, 30)
	if !ok {
		t.Fatal("获取锁应成功")
	}
	if msg := a.DistLockRelease(name, "wrong-token"); msg == "" {
		t.Fatal("非持有者释放应返回错误")
	}
	if _, still := a.DistLockAcquire(name, 30); still {
		t.Fatal("误释放不应生效")
	}
	if msg := a.DistLockRelease(name, tok); msg != "" {
		t.Fatalf("持有者释放应成功，得到 %q", msg)
	}
}

// TestDistLockRenewOnlyOwner 续期校验 owner，续期后 TTL 保持正数。
func TestDistLockRenewOnlyOwner(t *testing.T) {
	a := distLockTestApp(t)
	const name = "dl_renew"
	tok, ok := a.DistLockAcquire(name, 60)
	if !ok {
		t.Fatal("获取锁应成功")
	}
	if a.DistLockRenew(name, "wrong-token", 60) {
		t.Fatal("非持有者不应续期成功")
	}
	if !a.DistLockRenew(name, tok, 120) {
		t.Fatal("持有者续期应成功")
	}
	ttl, err := a.Redis.TTL("lock:" + name)
	if err != nil || ttl <= 60 || ttl > 120 {
		t.Fatalf("续期后 TTL 应升到 120 内，得到 %d（err=%v）", ttl, err)
	}
	a.DistLockRelease(name, tok)
}

// TestDistLockTTLExpires 锁到期可被其它持有者重新获取。
func TestDistLockTTLExpires(t *testing.T) {
	a := distLockTestApp(t)
	const name = "dl_expire"
	if _, ok := a.DistLockAcquire(name, 1); !ok {
		t.Fatal("获取锁应成功")
	}
	time.Sleep(1200 * time.Millisecond)
	if tok, ok := a.DistLockAcquire(name, 30); !ok || tok == "" {
		t.Fatal("TTL 到期后应可重新获取")
	} else {
		a.DistLockRelease(name, tok)
	}
}

// TestDistLockFallbackNoRedis Redis 不可用时退化为进程内互斥（仍然互斥）。
func TestDistLockFallbackNoRedis(t *testing.T) {
	a := &App{}
	const name = "dl_fallback"
	tok, ok := a.DistLockAcquire(name, 30)
	if !ok || tok == "" {
		t.Fatal("Redis 不可用应退化为进程内获取成功")
	}
	if _, ok := a.DistLockAcquire(name, 30); ok {
		t.Fatal("进程内退化也应保持互斥")
	}
	if msg := a.DistLockRelease(name, "wrong"); msg == "" {
		t.Fatal("非持有者释放应报错")
	}
	if msg := a.DistLockRelease(name, tok); msg != "" {
		t.Fatalf("持有者释放应成功，得到 %q", msg)
	}
	if _, ok := a.DistLockAcquire(name, 30); !ok {
		t.Fatal("释放后应可重新获取")
	}
}

// TestDistLockFallbackConcurrency 无 Redis 退化时：持锁期间并发尝试全部失败。
func TestDistLockFallbackConcurrency(t *testing.T) {
	a := &App{}
	const name = "dl_fallback_conc"
	if tok, ok := a.DistLockAcquire(name, 30); !ok {
		t.Fatal("首次获取应成功")
	} else {
		defer a.DistLockRelease(name, tok)
	}
	var wins int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, ok := a.DistLockAcquire(name, 30); ok {
				atomic.AddInt32(&wins, 1)
			}
		}()
	}
	wg.Wait()
	if wins != 0 {
		t.Fatalf("持锁期间并发获取应全部失败，得到 %d 个成功", wins)
	}
}

// TestDistLockEmptyNameValidation 空名称/空 token 拒绝获取与释放。
func TestDistLockEmptyNameValidation(t *testing.T) {
	a := &App{}
	if _, ok := a.DistLockAcquire("", 30); ok {
		t.Fatal("空名称不应获取成功")
	}
	if msg := a.DistLockRelease("", "t"); msg == "" {
		t.Fatal("空名称释放应报错")
	}
	if msg := a.DistLockRelease("dl_x", ""); msg == "" {
		t.Fatal("空 token 释放应报错")
	}
}

// TestDistLockKeepRenew 后台续期在持有期内保持锁 TTL，并随停止函数退出。
func TestDistLockKeepRenew(t *testing.T) {
	a := distLockTestApp(t)
	const name = "dl_keep"
	tok, ok := a.DistLockAcquire(name, 6)
	if !ok {
		t.Fatal("获取锁应成功")
	}
	stop := a.keepDistLock(name, tok, 6)
	time.Sleep(2300 * time.Millisecond) // > 6/3 = 2s，等待一次续期
	ttl, err := a.Redis.TTL("lock:" + name)
	if err != nil || ttl <= 3 {
		t.Fatalf("续期后 TTL 应保持 >3s，得到 %d（err=%v）", ttl, err)
	}
	stop()
	a.DistLockRelease(name, tok)
}
