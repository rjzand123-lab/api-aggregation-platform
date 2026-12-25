// 主动健康检查测试：连续失败触发 open、结果写表、分布式锁防重复与间隔节流。
package app

import (
	"testing"
	"time"

	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
)

func healthTestApp(t *testing.T) *App {
	t.Helper()
	pool, cleanup := testRedis(t)
	t.Cleanup(cleanup)
	return newTestApp(pool)
}

// TestHealthConsecutiveFailOpensCircuit 连续 N 次失败才触发渠道级 open。
func TestHealthConsecutiveFailOpensCircuit(t *testing.T) {
	a := healthTestApp(t)
	const id = 6601
	// 阈值默认 3：前两次不打开
	a.healthCheckAfterResult("channel", id, false)
	a.healthCheckAfterResult("channel", id, false)
	if got := a.CircuitStateOf("channel", id); got != cbStateClosed {
		t.Fatalf("连续失败 2 次不应 open，得到 %s", got)
	}
	a.healthCheckAfterResult("channel", id, false)
	if got := a.CircuitStateOf("channel", id); got != cbStateOpen {
		t.Fatalf("连续失败达阈值 3 次应 open，得到 %s", got)
	}
	if a.CircuitAllow("channel", id) {
		t.Fatal("健康检查触发的 open 应阻止放行")
	}
}

// TestHealthSuccessResetsFailureCount 成功清空连续失败计数，单次抖动不累积。
func TestHealthSuccessResetsFailureCount(t *testing.T) {
	a := healthTestApp(t)
	const id = 6602
	a.healthCheckAfterResult("account", id, false)
	a.healthCheckAfterResult("account", id, false)
	a.healthCheckAfterResult("account", id, true)
	a.healthCheckAfterResult("account", id, false)
	a.healthCheckAfterResult("account", id, false)
	if got := a.CircuitStateOf("account", id); got != cbStateClosed {
		t.Fatalf("成功重置后累计 2 次失败不应 open，得到 %s", got)
	}
}

// TestHealthProbeDoesNotTouchCooldown 探测失败只记熔断，不改冷却（不写 source_cd/kcd）。
func TestHealthProbeDoesNotTouchCooldown(t *testing.T) {
	a := healthTestApp(t)
	const id = 6603
	a.healthCheckAfterResult("channel", id, false)
	if keys, err := a.Redis.ScanAll("source_cd:*"); err == nil && len(keys) > 0 {
		t.Fatalf("健康检查不应写入源冷却键，发现 %v", keys)
	}
	if keys, err := a.Redis.ScanAll("kcd:*"); err == nil && len(keys) > 0 {
		t.Fatalf("健康检查不应写入密钥冷却键，发现 %v", keys)
	}
}

// TestHealthRunThrottledByInterval 未到间隔时 RunHealthChecks 直接返回 0。
func TestHealthRunThrottledByInterval(t *testing.T) {
	pool, cleanup := testRedis(t)
	t.Cleanup(cleanup)
	a := &App{Redis: pool, l1: newTTLCache(defaultTTLCacheMax)}
	now := time.Now().Unix()
	if err := a.Redis.SetEX("health:last_run", 120, Itoa(int(now))); err != nil {
		t.Fatal(err)
	}
	if n := a.RunHealthChecks(); n != 0 {
		t.Fatalf("未到间隔应跳过，得到 %d", n)
	}
}

// TestHealthRunLockPreventsDuplicate 分布式锁被占用时本轮跳过（避免多实例重复探测）。
func TestHealthRunLockPreventsDuplicate(t *testing.T) {
	a := healthTestApp(t)
	a.l1 = newTTLCache(defaultTTLCacheMax)
	a.DB = nil
	// 让间隔判定放行
	if err := a.Redis.SetEX("health:last_run", 120, "0"); err != nil {
		t.Fatal(err)
	}
	token, ok := a.DistLockAcquire(healthCheckLockName, 60)
	if !ok {
		t.Fatal("测试前置：应能先占用健康检查锁")
	}
	if n := a.RunHealthChecks(); n != 0 {
		t.Fatalf("锁被占用时应跳过，得到 %d", n)
	}
	a.DistLockRelease(healthCheckLockName, token)
}

// TestHealthRecordWritesTable 探测结果写 health_checks 表（缺表则跳过，不做 DDL）。
func TestHealthRecordWritesTable(t *testing.T) {
	cfg, err := config.Load("../..")
	if err != nil {
		t.Skipf("读不到配置，跳过：%v", err)
	}
	pool := mydb.Open(mydb.Config{
		Host: cfg.DB.Host, Port: cfg.DB.Port,
		User: cfg.DB.User, Pass: cfg.DB.Pass, DBName: cfg.DB.Name,
		Timeout: 5 * time.Second, PoolSize: 4,
	})
	if _, err := pool.Query("SELECT 1"); err != nil {
		t.Skipf("连不上 MySQL，跳过：%v", err)
	}
	a := &App{DB: pool}
	if !a.tableExists("health_checks") {
		t.Skipf("health_checks 表不存在（由 p4-migrate 创建），跳过")
	}
	const id = 799999001
	t.Cleanup(func() { pool.Exec("DELETE FROM health_checks WHERE target_id = ?", id) })

	a.healthCheckRecord("channel", id, "http", true, 120, 200, "连接正常")
	a.healthCheckRecord("channel", id, "http", false, 80, 0, "上游 HTTP 502")
	row, err := pool.QueryRow(
		"SELECT ok, status_code, error_message FROM health_checks WHERE target_id = ? ORDER BY id DESC LIMIT 1", id)
	if err != nil {
		t.Fatalf("写入后应能读到记录：%v", err)
	}
	if intOf(row, "ok") != 0 || intOf(row, "status_code") != 0 {
		t.Fatalf("失败记录字段不符：%v", row)
	}
	if strOf(row, "error_message") == "" {
		t.Fatal("失败记录应保留错误原因")
	}
	// 回读状态接口：最新一条是失败（该 App 只连 DB，health 取自表）
	st := a.HealthCheckStatus("channel", id)
	if st == nil || st["health"] != "failed" {
		t.Fatalf("状态接口应显示 failed，得到 %v", st)
	}
}

// TestHealthStatusOffline 无 DB/Redis 时状态接口仍返回脱敏骨架。
func TestHealthStatusOffline(t *testing.T) {
	st := (&App{}).HealthCheckStatus("channel", 6604)
	if st == nil || st["scope"] != "channel" || st["health"] != "unknown" {
		t.Fatalf("离线状态骨架不符：%v", st)
	}
	_ = st
	if st := (&App{}).HealthCheckStatus("bogus", 6604); st != nil {
		t.Fatalf("非法 scope 应返回 nil，得到 %v", st)
	}
	if st := (&App{}).HealthCheckStatus("channel", 0); st != nil {
		t.Fatalf("非法 target 应返回 nil，得到 %v", st)
	}
}
