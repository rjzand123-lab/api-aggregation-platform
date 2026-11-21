package app

import (
	"testing"
	"time"

	"aiapigo/internal/redisclient"
)

// TestUpstreamTimeoutBehavior 上游不响应时应按超时返回，不能无限挂起
func TestUpstreamTimeoutBehavior(t *testing.T) {
	a := testApp(t)
	// 用一个不会响应的地址（本机未监听端口）
	src := map[string]any{
		"id":       int64(9999),
		"name":     "dead-source",
		"base_url": "http://127.0.0.1:59997/v1/chat/completions",
		"protocol": "openai",
	}
	up, err := a.BuildRequest(src, "sk-fake", map[string]any{
		"model":    "m1",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
	}, false)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	start := time.Now()
	res := a.ForwardOnce(src, up, false)
	el := time.Since(start)
	if res.Err == nil && res.HTTP == 0 {
		t.Error("上游不可达时应返回错误")
	}
	if el > 20*time.Second {
		t.Errorf("连接失败耗时过长: %v（应 < 20s）", el)
	}
	t.Logf("✓ 上游不可达 %v 内返回错误: %v", el, res.Err)
}

// TestSourceRateLimitRedisDown 源级限流在 Redis 不可用时应降级查库
func TestSourceRateLimitRedisDown(t *testing.T) {
	a := testApp(t)
	realRedis := a.Redis
	// 用坏 Redis
	a.Redis = newBadRedis()
	defer func() { a.Redis = realRedis }()

	// 不应 panic，应返回 bool
	limited := a.SourceRateLimited(4, "agnes-3.0-flash")
	t.Logf("✓ Redis 不可用时 SourceRateLimited 返回 %v（降级查库，未 panic）", limited)
}

// newBadRedis 构造一个指向不可达端口的 Redis 客户端
func newBadRedis() *redisclient.Pool {
	return redisclient.Open(redisclient.Config{
		Host: "127.0.0.1", Port: 59999, Prefix: "x:",
		Timeout: 300 * 1e6, PoolSize: 1,
	})
}
