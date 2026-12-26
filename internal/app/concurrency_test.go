// 阶段 7 T7.7 并发上限单测（纯内存，不碰 DB/Redis）。
package app

import (
	"sync"
	"sync/atomic"
	"testing"
)

// TestConcurrencyAcquireRejectAndRelease 达到上限拒绝，释放后可再进
func TestConcurrencyAcquireRejectAndRelease(t *testing.T) {
	ResetConcurrency()
	defer ResetConcurrency()
	a := &App{}
	c := &Client{KeyID: 9001, Key: map[string]any{"max_concurrent": float64(2)}}

	// 上限 2：前两次成功，第三次拒绝
	rel1, ok1 := a.Acquire(c)
	rel2, ok2 := a.Acquire(c)
	rel3, ok3 := a.Acquire(c)
	if !ok1 || !ok2 {
		t.Fatalf("前两次应成功: ok1=%v ok2=%v", ok1, ok2)
	}
	if ok3 {
		t.Fatalf("第三次应超限被拒（上限 2）")
	}
	rel3() // 被拒时的 noop release 调用不应改计数
	if got := a.ConcurrencyInUse(9001); got != 2 {
		t.Fatalf("在飞数应为 2，实际 %d", got)
	}
	// 释放一个后可再进
	rel1()
	if got := a.ConcurrencyInUse(9001); got != 1 {
		t.Fatalf("释放后在飞数应为 1，实际 %d", got)
	}
	rel4, ok4 := a.Acquire(c)
	if !ok4 {
		t.Fatalf("释放后应能再次占用")
	}
	rel2()
	rel4()
	if got := a.ConcurrencyInUse(9001); got != 0 {
		t.Fatalf("全部释放后应归零，实际 %d", got)
	}
}

// TestConcurrencyReleaseIdempotent 释放幂等：重复调用只减一次
func TestConcurrencyReleaseIdempotent(t *testing.T) {
	ResetConcurrency()
	defer ResetConcurrency()
	a := &App{}
	c := &Client{KeyID: 9002, Key: map[string]any{"max_concurrent": float64(1)}}

	rel, ok := a.Acquire(c)
	if !ok {
		t.Fatalf("首次占用应成功")
	}
	rel()
	rel() // 重复释放：若计数被减成负数，下面的并发占用就会出错
	rel()
	if got := a.ConcurrencyInUse(9002); got != 0 {
		t.Fatalf("幂等释放后应归零，实际 %d", got)
	}
	// 计数没变负：上限 1 仍能正常占用一次、拒绝一次
	r2, ok2 := a.Acquire(c)
	if !ok2 {
		t.Fatalf("重复释放后应仍能占用（计数未被减成负数）")
	}
	if _, ok3 := a.Acquire(c); ok3 {
		t.Fatalf("上限 1 时第二次占用应被拒")
	}
	r2()
}

// TestConcurrencyLimitZeroUnlimited 上限 0 = 不限：永远放行且不计数
func TestConcurrencyLimitZeroUnlimited(t *testing.T) {
	ResetConcurrency()
	defer ResetConcurrency()
	a := &App{}
	c := &Client{KeyID: 9003, Key: map[string]any{"max_concurrent": float64(0)}}
	for i := 0; i < 50; i++ {
		rel, ok := a.Acquire(c)
		if !ok {
			t.Fatalf("上限 0 应不限，第 %d 次被拒", i)
		}
		rel()
	}
	if got := a.ConcurrencyInUse(9003); got != 0 {
		t.Fatalf("不限并发时不应留下计数，实际 %d", got)
	}
}

// TestConcurrencyNoNilPanic 空 Client / KeyID <= 0 不 panic，安全放行
func TestConcurrencyNoNilPanic(t *testing.T) {
	ResetConcurrency()
	a := &App{}
	for _, c := range []*Client{nil, {}, {KeyID: 0}, {KeyID: -1}} {
		rel, ok := a.Acquire(c)
		if !ok {
			t.Fatalf("非法 Client 应放行（不误伤），实际被拒: %+v", c)
		}
		rel() // 不应 panic
	}
	if got := a.ConcurrencyInUse(0); got != 0 {
		t.Fatalf("非法 Key 不应登记计数，实际 %d", got)
	}
}

// TestConcurrencyAcquireKeyExplicitLimit AcquireKey 用显式上限，不读 Client
func TestConcurrencyAcquireKeyExplicitLimit(t *testing.T) {
	ResetConcurrency()
	defer ResetConcurrency()
	a := &App{}
	c := &Client{KeyID: 9004, Key: map[string]any{"max_concurrent": float64(99)}}
	// 显式给上限 1：即使 Client 里写着 99 也按 1 判
	r1, ok1 := a.AcquireKey(c, 1)
	if !ok1 {
		t.Fatalf("第一次应成功")
	}
	if _, ok2 := a.AcquireKey(c, 1); ok2 {
		t.Fatalf("显式上限 1 的第二次应被拒")
	}
	r1()
}

// TestConcurrencyParallel 并发压测：上限 4 下 200 个 goroutine 同时抢，
// 任一时刻的在飞数都不超过上限，全部结束后归零（无泄漏）。
func TestConcurrencyParallel(t *testing.T) {
	ResetConcurrency()
	defer ResetConcurrency()
	a := &App{}
	c := &Client{KeyID: 9005, Key: map[string]any{"max_concurrent": float64(4)}}

	const limit = 4
	var inFlight atomic.Int64
	var peek atomic.Int64
	var admitted atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rel, ok := a.Acquire(c)
			if !ok {
				return
			}
			admitted.Add(1)
			cur := inFlight.Add(1)
			for {
				p := peek.Load()
				if cur <= p || peek.CompareAndSwap(p, cur) {
					break
				}
			}
			// 模拟请求处理：短临界区
			for k := 0; k < 20; k++ {
				_ = k
			}
			inFlight.Add(-1)
			rel()
		}()
	}
	wg.Wait()
	if admitted.Load() == 0 {
		t.Fatalf("200 个并发请求一个都没被放行（CAS 逻辑有问题）")
	}
	if p := peek.Load(); p > limit {
		t.Fatalf("任一时刻在飞数不应超过上限 %d，实测峰值 %d", limit, p)
	}
	if got := a.ConcurrencyInUse(9005); got != 0 {
		t.Fatalf("全部请求结束后应归零（无泄漏），实际 %d", got)
	}
}

// TestConcurrencyKeysIsolated 不同 Key 的并发计数互不影响
func TestConcurrencyKeysIsolated(t *testing.T) {
	ResetConcurrency()
	defer ResetConcurrency()
	a := &App{}
	c1 := &Client{KeyID: 9006, Key: map[string]any{"max_concurrent": float64(1)}}
	c2 := &Client{KeyID: 9007, Key: map[string]any{"max_concurrent": float64(1)}}
	r1, ok1 := a.Acquire(c1)
	r2, ok2 := a.Acquire(c2)
	if !ok1 || !ok2 {
		t.Fatalf("两个不同 Key 各自占用应都成功: %v %v", ok1, ok2)
	}
	// c1 已满，但 c2 不受影响（已占用）；c1 再抢应拒
	if _, ok := a.Acquire(c1); ok {
		t.Fatalf("c1 已达上限，应被拒")
	}
	r1()
	r2()
	if a.ConcurrencyInUse(9006) != 0 || a.ConcurrencyInUse(9007) != 0 {
		t.Fatalf("两个 Key 释放后都应归零")
	}
}

// TestConcurrencyKeySemantic 键语义：conc:key:<id>
func TestConcurrencyKeySemantic(t *testing.T) {
	if got := concurrencyKey(42); got != "conc:key:42" {
		t.Fatalf("并发计数键应为 conc:key:42，实际 %q", got)
	}
}
