package app

import (
	"testing"
	"time"
)

// TestSourceRateLimitedActuallyCounts 源级限流必须真的计数
//
// 这是一次真实故障的回归测试：IncrWithTTL 的 Lua 脚本因 DoPrefixed 给脚本内容
// 加了前缀而编译失败，错误被吞掉后走了「降级查 DB」路径；而 DB 里的
// rate_counters 表 Go 侧从不写入，于是永远返回「未限流」。
// 表现为限流功能静默失效——压测时看到的是上游 429，而不是本地限流。
func TestSourceRateLimitedActuallyCounts(t *testing.T) {
	a := testApp(t)
	sid := 4
	key := "rate:source:" + itoa(sid)
	a.Redis.Del(key)

	// 第一次调用应写入计数 1
	if a.SourceRateLimited(sid, "") {
		t.Fatal("第一次调用不应被判限流")
	}
	v, err := a.Redis.Get(key)
	if err != nil {
		t.Fatalf("限流计数未写入 Redis: %v（说明 Lua 脚本或降级路径有问题）", err)
	}
	if v != "1" {
		t.Errorf("计数应为 1，实际 %q", v)
	}
	ttl, _ := a.Redis.TTL(key)
	if ttl < 1 || ttl > 60 {
		t.Errorf("TTL 应接近 60，实际 %d（TTL=-1 会导致源永久不可用）", ttl)
	}
	t.Logf("✓ 计数=%s TTL=%d", v, ttl)

	// 递增测试
	for i := 0; i < 3; i++ {
		a.SourceRateLimited(sid, "")
	}
	v2, _ := a.Redis.Get(key)
	if v2 != "4" {
		t.Errorf("4 次调用后计数应为 4，实际 %q", v2)
	}

	// 超限测试：直接设成上限
	limit := a.Cfg.Limits.SourceMinute
	if limit <= 0 {
		limit = 60
	}
	a.Redis.SetEX(key, 60, itoa(limit))
	if !a.SourceRateLimited(sid, "") {
		t.Error("达到上限后应判为限流")
	}
	t.Logf("✓ 达到上限 %d 后正确判为限流", limit)
	a.Redis.Del(key)
}

// TestSourceCooldownHitsTTL 冷却命中计数必须有 TTL
func TestSourceCooldownHitsTTL(t *testing.T) {
	a := testApp(t)
	key := "source_cd_hits:4"
	a.Redis.Del(key)
	for i := 0; i < 3; i++ {
		a.sourceCooldownHits(4, true)
	}
	ttl, _ := a.Redis.TTL(key)
	if ttl < 1 || ttl > 3600 {
		t.Errorf("冷却计数 TTL 应接近 3600，实际 %d", ttl)
	}
	t.Logf("✓ 冷却计数 TTL=%d", ttl)
	a.Redis.Del(key)
}

var _ = time.Now
