package app

import (
	"testing"

	"aiapigo/internal/redisclient"
)

// TestRedisDownDegradation Redis 不可达时，读路径应降级到 DB 而不是直接失败
func TestRedisDownDegradation(t *testing.T) {
	a := testApp(t)
	// 用一个不存在的端口模拟 Redis 不可达
	bad := redisclient.Open(redisclient.Config{
		Host: "127.0.0.1", Port: 59999, Prefix: "test:",
		Timeout: 500 * 1e6, PoolSize: 2,
	})
	defer bad.Close()

	if err := bad.Ping(); err == nil {
		t.Fatal("应连接失败")
	} else {
		t.Logf("✓ 不可达时 Ping 返回错误: %v", err)
	}

	// 读操作应返回错误而非 panic
	if _, err := bad.Get("k"); err == nil {
		t.Error("不可达时 Get 应返回错误")
	} else {
		t.Logf("✓ Get 返回错误（不 panic）: %v", err)
	}

	// 设置一个临时 App，Redis 指向坏端口，验证 sources 加载仍能工作（降级到 DB）
	realRedis := a.Redis
	a.Redis = bad
	defer func() { a.Redis = realRedis }()
	a.l1.clear()

	// 清掉 L1，强制走 DB
	sources := a.SourcesEnabled()
	if len(sources) == 0 {
		t.Error("Redis 不可达时 SourcesEnabled 应降级到 DB 并返回数据")
	} else {
		t.Logf("✓ Redis 不可达时 SourcesEnabled 降级成功，返回 %d 个源", len(sources))
	}
}
