package app

import (
	"testing"

	"aiapigo/internal/redisclient"
)

// 为什么这两个测试要改（2026-11-22）：
//
// 它们原先假设 SourceRateLimited 会「INCR 后返回是否超限」，即查询即计数。
// 那个语义已被证明是缺陷（选源循环里每遍历一个源就 +1，一次请求消耗 N 份配额，
// 详见 cooldown.go 中 SourceRateLimited 的注释）：兜底源越多耗尽越快，
// 最终所有源同时越线 → 503「没有可用的 API 源」。
//
// 现在语义拆成两个函数：
//   SourceRateLimited —— 纯只读判断
//   RateHitSource     —— 显式计数（只在真正发往上游时调用）
//
// 但这两个测试要验证的**核心不变量没有变**：Redis 不可用时，
// 限流不得静默失效。所以改为用 RateHitSource 驱动计数、
// SourceRateLimited 做判断，其余意图原样保留。

// brokenRedis 返回一个连不上的 Redis（端口 59999 无人监听）
func brokenRedis() *redisclient.Pool {
	return redisclient.Open(redisclient.Config{
		Host: "127.0.0.1", Port: 59999, Prefix: "x:",
		Timeout: 200 * 1e6, PoolSize: 1,
	})
}

// TestRateLimitFallbackLimits Redis 不可用时，达到上限必须真的限流
func TestRateLimitFallbackLimits(t *testing.T) {
	a := testApp(t)
	realRedis := a.Redis
	a.Redis = brokenRedis()
	defer func() { a.Redis = realRedis }()

	sid := 8888
	period := a.Now().Format("2006-01-02 15:04")
	ckey := "source:" + itoa(sid)
	a.DB.Exec("DELETE FROM rate_counters WHERE ckey = ? AND period = ?", ckey, period)
	defer a.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", ckey)

	limit := a.Cfg.Limits.SourceMinute
	if limit <= 0 {
		limit = 60
	}

	// 计数未达上限时不限流
	for i := 0; i < limit; i++ {
		if a.SourceRateLimited(sid, "") {
			t.Fatalf("第 %d 次就限流了（上限 %d）", i+1, limit)
		}
		a.RateHitSource(sid) // 显式计数（模拟真实发请求）
	}
	// 达到上限后必须限流
	if !a.SourceRateLimited(sid, "") {
		t.Errorf("计数达到上限 %d 后应限流，实际未限流（限流静默失效）", limit)
	}
	row, _ := a.DB.QueryRow("SELECT count FROM rate_counters WHERE ckey=? AND period=?", ckey, period)
	t.Logf("✓ 降级路径生效：%d 次计数后限流，DB count=%d", limit, intOf(row, "count"))
}

// TestRateLimitFallbackCounts Redis 不可用时降级路径必须真的写 DB
//
// 这是一次「静默失效」的回归测试：原降级路径只 SELECT 不 INSERT，
// 而 rate_counters 由 rate_hit/rate_get 写入——这两个函数在降级路径里从未被调用。
// 结果是 Redis 一挂，限流就完全失效，所有压力直接传导到上游。
func TestRateLimitFallbackCounts(t *testing.T) {
	a := testApp(t)
	realRedis := a.Redis
	a.Redis = brokenRedis()
	defer func() { a.Redis = realRedis }()

	sid := 9999
	ckey := "source:" + itoa(sid)
	a.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", ckey)
	defer a.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", ckey)

	a.RateHitSource(sid)
	row, err := a.DB.QueryRow("SELECT count FROM rate_counters WHERE ckey = ?", ckey)
	if err != nil || row == nil {
		t.Fatal("降级路径未写入 rate_counters（限流会静默失效）")
	}
	if c := intOf(row, "count"); c != 1 {
		t.Errorf("count 应为 1，实际 %d", c)
	}
	t.Logf("✓ 降级路径正确写入 DB")
}

// TestRateLimitedReadOnlyUnderFallback Redis 不可用时，查询同样不得写库
//
// 降级路径原本容易写成「查询也 UPSERT」，那会复现同一个缺陷：读操作污染配额。
func TestRateLimitedReadOnlyUnderFallback(t *testing.T) {
	a := testApp(t)
	realRedis := a.Redis
	a.Redis = brokenRedis()
	defer func() { a.Redis = realRedis }()

	sid := 7777
	period := a.Now().Format("2006-01-02 15:04")
	ckey := "source:" + itoa(sid)
	// 预置一个未达上限的计数
	a.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", ckey)
	a.DB.Exec("INSERT INTO rate_counters (ckey, period, count) VALUES (?,?,5)", ckey, period)
	defer a.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", ckey)

	for i := 0; i < 50; i++ {
		a.SourceRateLimited(sid, "")
	}
	row, _ := a.DB.QueryRow("SELECT count FROM rate_counters WHERE ckey=? AND period=?", ckey, period)
	if c := intOf(row, "count"); c != 5 {
		t.Fatalf("❌ 降级路径的查询改变了计数：5 → %d（读操作写脏了配额）", c)
	}
	t.Logf("✓ 降级路径查询只读，计数保持 5")
}