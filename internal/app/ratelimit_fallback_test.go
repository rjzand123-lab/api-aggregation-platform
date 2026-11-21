package app

import (
	"testing"

	"aiapigo/internal/redisclient"
)

// TestRateLimitFallbackLimits Redis 不可用时，达到上限必须真的限流
func TestRateLimitFallbackLimits(t *testing.T) {
	a := testApp(t)
	realRedis := a.Redis
	a.Redis = redisclient.Open(redisclient.Config{
		Host: "127.0.0.1", Port: 59999, Prefix: "x:",
		Timeout: 200 * 1e6, PoolSize: 1,
	})
	defer func() { a.Redis = realRedis }()

	sid := 8888
	period := a.Now().Format("2006-01-02 15:04")
	ckey := "source:" + itoa(sid)
	a.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", ckey)
	defer a.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", ckey)

	limit := a.Cfg.Limits.SourceMinute
	if limit <= 0 {
		limit = 60
	}

	// 前 limit 次不应限流
	for i := 0; i < limit; i++ {
		if a.SourceRateLimited(sid, "") {
			t.Fatalf("第 %d 次就限流了（上限 %d）", i+1, limit)
		}
	}
	// 第 limit+1 次应限流
	if !a.SourceRateLimited(sid, "") {
		t.Errorf("超过上限 %d 后应限流，实际未限流", limit)
	}
	row, _ := a.DB.QueryRow("SELECT count FROM rate_counters WHERE ckey=? AND period=?", ckey, period)
	t.Logf("✓ 降级路径生效：%d 次后限流，DB count=%d", limit+1, intOf(row, "count"))
}

// TestRateLimitFallbackCounts Redis 不可用时降级路径必须真的写 DB
//
// 这是一次「静默失效」的回归测试：原降级路径只 SELECT 不 INSERT，
// 而 rate_counters 由 rate_hit/rate_get 写入——这两个函数在降级路径里从未被调用。
// 结果是 Redis 一挂，限流就完全失效，所有压力直接传导到上游。
func TestRateLimitFallbackCounts(t *testing.T) {
	a := testApp(t)
	realRedis := a.Redis
	a.Redis = redisclient.Open(redisclient.Config{
		Host: "127.0.0.1", Port: 59999, Prefix: "x:",
		Timeout: 200 * 1e6, PoolSize: 1,
	})
	defer func() { a.Redis = realRedis }()

	sid := 9999
	ckey := "source:" + itoa(sid)
	a.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", ckey)
	defer a.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", ckey)

	a.SourceRateLimited(sid, "")
	row, err := a.DB.QueryRow("SELECT count FROM rate_counters WHERE ckey = ?", ckey)
	if err != nil || row == nil {
		t.Fatal("降级路径未写入 rate_counters（限流会静默失效）")
	}
	if c := intOf(row, "count"); c != 1 {
		t.Errorf("count 应为 1，实际 %d", c)
	}
	t.Logf("✓ 降级路径正确写入 DB")
}
