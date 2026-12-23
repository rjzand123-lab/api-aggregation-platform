// 会话级熔断的单元测试。
//
// Redis 不可用的降级断言是重点：熔断设施挂掉时绝不能把所有请求拦下。
package app

import (
	"os"
	"strconv"
	"testing"

	"aiapigo/internal/redisclient"
)

// circuitRedis 测试专用连接池，键前缀与生产完全隔离。
// Redis 不可用时返回 nil，调用方按「降级路径」断言。
func circuitRedis(t *testing.T) *redisclient.Pool {
	t.Helper()
	host := os.Getenv("TEST_REDIS_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	port := 6379
	if p := os.Getenv("TEST_REDIS_PORT"); p != "" {
		if n, err := strconv.Atoi(p); err == nil {
			port = n
		}
	}
	pool := redisclient.Open(redisclient.Config{
		Host:   host,
		Port:   port,
		Prefix: "test_modcircuit:" + strconv.Itoa(os.Getpid()) + ":",
	})
	if err := pool.Ping(); err != nil {
		pool.Close()
		return nil
	}
	return pool
}

// circuitKeyOf 每个用例用独立会话键，避免熔断状态在用例之间互相污染。
func circuitKeyOf(t *testing.T) string {
	return "sess-" + t.Name()
}

func TestModerationCircuitEmptyKeyIsInert(t *testing.T) {
	pool := circuitRedis(t)
	if pool != nil {
		defer pool.Close()
	}
	a := &App{Redis: pool}
	for _, key := range []string{"", "   "} {
		if a.ModerationCircuitOpen(key) {
			t.Fatalf("空会话键不得处于熔断状态：%q", key)
		}
		a.ModerationCircuitTrip(key, "risk:block") // 不得 panic
		if a.ModerationCircuitOpen(key) {
			t.Fatalf("空会话键 Trip 后也不得熔断：%q", key)
		}
		if a.ModerationCircuitReset(key) {
			t.Fatalf("空会话键 Reset 必须返回 false：%q", key)
		}
	}
}

func TestModerationCircuitTripThenReset(t *testing.T) {
	pool := circuitRedis(t)
	if pool == nil {
		t.Skip("Redis 不可用，跳过有状态用例")
	}
	defer pool.Close()
	a := &App{Redis: pool}
	key := circuitKeyOf(t)
	defer a.ModerationCircuitReset(key)

	if a.ModerationCircuitOpen(key) {
		t.Fatal("初始状态不得熔断")
	}
	a.ModerationCircuitTrip(key, "jailbreak:priority_override")
	if !a.ModerationCircuitOpen(key) {
		t.Fatal("Trip 之后必须处于熔断状态")
	}
	if !a.ModerationCircuitReset(key) {
		t.Fatal("Reset 必须返回已删除")
	}
	if a.ModerationCircuitOpen(key) {
		t.Fatal("Reset 之后不得熔断")
	}
	if a.ModerationCircuitReset(key) {
		t.Fatal("重复 Reset 不得再返回 true")
	}
}

// Redis 不存在时必须降级为不熔断：设施故障不得把请求全部拦下。
func TestModerationCircuitDegradesWhenRedisUnavailable(t *testing.T) {
	a := &App{}
	a.ModerationCircuitTrip("sess", "x")
	if a.ModerationCircuitOpen("sess") {
		t.Fatal("无 Redis 时 Open 必须返回 false")
	}
	if a.ModerationCircuitReset("sess") {
		t.Fatal("无 Redis 时 Reset 必须返回 false")
	}
	var nilApp *App
	if nilApp.ModerationCircuitOpen("sess") {
		t.Fatal("nil App 时 Open 必须返回 false")
	}
	nilApp.ModerationCircuitTrip("sess", "x")
}

// 连不上的 Redis 同样降级为不熔断（而不是报错或拦下）。
func TestModerationCircuitDegradesWhenRedisDead(t *testing.T) {
	// 端口 1 必然连不上，模拟 Redis 故障。
	dead := redisclient.Open(redisclient.Config{Host: "127.0.0.1", Port: 1, Prefix: "test_modcircuit_dead:"})
	defer dead.Close()
	a := &App{Redis: dead}
	a.ModerationCircuitTrip("sess", "x")
	if a.ModerationCircuitOpen("sess") {
		t.Fatal("Redis 连不上时 Open 必须返回 false")
	}
}
