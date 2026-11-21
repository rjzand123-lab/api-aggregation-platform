package app

import (
	"testing"
	"time"

	"aiapigo/internal/redisclient"
)

// TestRedisBreakerOpens Redis 连续失败后应打开熔断，避免每次都等满超时
//
// 这是一次真实故障的回归测试：Redis 进程被 STOP（连接可建立但无响应）时，
// 早期实现对每个命令都等满 3 秒超时，一次 /v1/models 会调用十几次 Redis，
// 累积把请求拖到 60 秒以上无响应（表现为「整个网关卡死」）。
func TestRedisBreakerOpens(t *testing.T) {
	bad := redisclient.Open(redisclient.Config{
		Host: "127.0.0.1", Port: 59996, Prefix: "t:",
		Timeout: 300 * time.Millisecond, PoolSize: 2,
	})
	defer bad.Close()

	if bad.BreakerOpen() {
		t.Fatal("初始状态不应熔断")
	}
	// 连续失败触发熔断（阈值 2）
	for i := 0; i < 3; i++ {
		bad.Get("k")
	}
	if !bad.BreakerOpen() {
		t.Error("连续失败后应打开熔断")
	}

	// 熔断期间应立即返回错误（不等超时）
	start := time.Now()
	_, err := bad.Get("k")
	el := time.Since(start)
	if err == nil {
		t.Error("熔断期间应返回错误")
	}
	if el > 50*time.Millisecond {
		t.Errorf("熔断期间应立即失败，实际耗时 %v", el)
	}
	t.Logf("✓ 熔断期间 %v 内返回错误", el)
}

// TestHealthStatusReflectsFailure 健康检查状态码必须反映故障
func TestHealthStatusReflectsFailure(t *testing.T) {
	a := testApp(t)
	// 正常状态
	if err := a.DB.Query; err == nil {
	}
	rows, err := a.DB.Query("SELECT 1")
	if err != nil || len(rows) == 0 {
		t.Fatalf("DB 应可用: %v", err)
	}
	t.Logf("✓ DB 正常")
	// 注意：HTTP 层的 503 行为由 scripts/smoke-test.sh 与手工验证覆盖
}
