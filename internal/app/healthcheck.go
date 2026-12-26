// 主动健康检查：定时探测渠道/账号，结果写 health_checks，连续失败才触发熔断。
package app

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync/atomic"
	"time"
)

const (
	healthCheckLockName    = "health_check"
	healthCheckLockTTL     = 600
	healthCheckMinInterval = 5
	healthCheckFailTTL     = 6 * 3600
)

// healthCheckLogOnce 落表失败只告警一次（表未建/DB 不可用时跳过记录）
var healthCheckLogOnce atomic.Bool

// HealthCheckEnabled 主动健康检查是否开启（settings.dispatch_health_check_enabled）
func (a *App) HealthCheckEnabled() bool {
	if a == nil {
		return false
	}
	return a.SettingBool("dispatch_health_check_enabled")
}

// HealthCheckInterval 主动检查间隔秒数（settings.dispatch_health_interval，最小 5 秒）
func (a *App) HealthCheckInterval() int {
	n := 60
	if a != nil {
		if v := a.SettingIntBounded("dispatch_health_interval"); v > 0 {
			n = v
		}
	}
	if n < healthCheckMinInterval {
		n = healthCheckMinInterval
	}
	return n
}

// HealthFailThreshold 连续探测失败触发熔断的阈值（settings.dispatch_health_fail_threshold）
func (a *App) HealthFailThreshold() int {
	n := 3
	if a != nil {
		if v := a.SettingIntBounded("dispatch_health_fail_threshold"); v > 0 {
			n = v
		}
	}
	return n
}

// RunHealthChecks 主动健康检查一轮：按间隔节流、分布式锁防多实例重复。
//
// 渠道级探测复用 ProbeSource（最小请求路径）；账号级做凭据完整性校验
// （CredentialError）与冷却/熔断聚合降级，不做外呼以免放大流量。
// 结果写 health_checks（表不存在跳过）；连续 N 次失败才触发熔断（不直接改冷却）。
func (a *App) RunHealthChecks() int { n, _ := a.runHealthChecks(context.Background()); return n }
func (a *App) runHealthChecks(ctx context.Context) (int, error) {
	if a == nil || a.DB == nil || !a.HealthCheckEnabled() {
		return 0, nil
	}
	if !a.healthCheckDue() {
		return 0, nil
	}
	token, ok := a.DistLockAcquire(healthCheckLockName, healthCheckLockTTL)
	if !ok {
		return 0, nil
	}
	defer a.DistLockRelease(healthCheckLockName, token)

	n := 0
	var err error
	for _, src := range a.SourcesEnabled() {
		if intOf(src, "id") <= 0 {
			continue
		}
		if ctx.Err() != nil {
			return n, ctx.Err()
		}
		if !a.healthCheckSource(src) {
			err = errors.New("渠道健康检查失败，详见 health_checks")
		}
		n++
		n += a.healthCheckAccountChecks(src)
	}
	if err == nil {
		a.healthCheckMarkRun()
	}
	return n, err
}

// healthCheckDue 按 dispatch_health_interval 节流：上次运行未到间隔返回 false。
func (a *App) healthCheckDue() bool {
	if a.Redis == nil {
		return true
	}
	v, err := a.Redis.Get("health:last_run")
	if err != nil || v == "" {
		return true
	}
	return time.Now().Unix()-int64(atoiSafe(v)) >= int64(a.HealthCheckInterval())
}

// healthCheckMarkRun 记录本轮运行时间戳（TTL=2×间隔，避免长期滞留）
func (a *App) healthCheckMarkRun() {
	if a.Redis == nil {
		return
	}
	_ = a.Redis.SetEX("health:last_run", a.HealthCheckInterval()*2, Itoa(int(time.Now().Unix())))
}

// healthCheckSource 渠道级探测：探测结果写表并更新连续失败计数。
func (a *App) healthCheckSource(src map[string]any) bool {
	sid := intOf(src, "id")
	start := time.Now()
	res := a.ProbeSource(src)
	latency := int(time.Since(start).Milliseconds())
	status := 0
	if res.OK {
		status = 200
	}
	a.healthCheckRecord("channel", sid, "http", res.OK, latency, status, res.Message)
	a.healthCheckAfterResult("channel", sid, res.OK)
	return res.OK
}

// healthCheckAccountChecks 账号级检查：凭据完整性 + 冷却/熔断聚合（不主动外呼）。
func (a *App) healthCheckAccountChecks(src map[string]any) int {
	keys := a.SourceKeysEnabled(intOf(src, "id"))
	if len(keys) == 0 {
		return 0
	}
	protocol := strings.ToLower(strings.TrimSpace(strOf(src, "protocol")))
	done := 0
	for _, sk := range keys {
		keyID := intOf(sk, "id")
		if keyID <= 0 {
			continue
		}
		plain := a.KeyDecrypt(strOf(sk, "key_value"))
		msg := CredentialError(protocol, plain)
		ok := msg == ""
		a.healthCheckRecord("account", keyID, "credential", ok, 0, 0, msg)
		a.healthCheckAfterResult("account", keyID, ok)
		done++
	}
	return done
}

// healthCheckAfterResult 连续失败计数：达标才触发 CircuitRecordFailure。
//
// 成功清计数；失败累加并在达阈值后重置，避免每轮探测都重复打开熔断。
func (a *App) healthCheckAfterResult(scope string, targetID int, ok bool) {
	if a.Redis == nil {
		return
	}
	key := "health:fail:" + scope + ":" + Itoa(targetID)
	if ok {
		_, _ = a.Redis.Del(key)
		return
	}
	n, err := a.Redis.IncrWithTTL(key, healthCheckFailTTL)
	if err != nil {
		return
	}
	if int(n) >= a.HealthFailThreshold() {
		a.CircuitRecordFailure(scope, targetID, "health")
		// 达阈值即触发渠道/账号级 open（熔断器仍按自身退避档位计算时长）
		if a.CircuitStateOf(scope, targetID) != cbStateOpen {
			a.cbForceOpen(scope, targetID, "health")
		}
		_, _ = a.Redis.Del(key)
	}
}

// healthCheckRecord 写 health_checks（表不存在/DB 不可用只告警一次）
func (a *App) healthCheckRecord(scope string, targetID int, checkType string, ok bool, latency, status int, msg string) {
	if a == nil || a.DB == nil {
		return
	}
	okInt := 0
	if ok {
		okInt = 1
	}
	msg = TruncRunes(strings.TrimSpace(msg), 255)
	_, _, err := a.DB.Exec(
		`INSERT INTO health_checks (scope, target_id, check_type, ok, latency_ms, status_code, error_message)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		scope, targetID, checkType, okInt, latency, status, msg)
	if err != nil && healthCheckLogOnce.CompareAndSwap(false, true) {
		log.Printf("健康检查落表失败（表未建或 DB 不可用，跳过记录）: %v", err)
	}
}

// HealthCheckStatus 管理端查询某目标的健康检查状态（脱敏：无凭据）。
func (a *App) HealthCheckStatus(scope string, targetID int) map[string]any {
	s, _ := normalizeCBScope(scope, 1)
	if s == "" || targetID <= 0 {
		return nil
	}
	out := map[string]any{
		"scope":     s,
		"target_id": targetID,
		"circuit":   a.CircuitStateOf(s, targetID),
		"health":    "unknown",
	}
	if a == nil {
		return out
	}
	if a.Redis != nil {
		if v, err := a.Redis.Get("health:fail:" + s + ":" + Itoa(targetID)); err == nil && v != "" {
			out["consecutive_fail"] = atoiSafe(v)
		}
	}
	if a.DB == nil {
		return out
	}
	row, err := a.DB.QueryRow(
		`SELECT check_type, ok, latency_ms, status_code, error_message, checked_at
		 FROM health_checks WHERE scope = ? AND target_id = ?
		 ORDER BY id DESC LIMIT 1`, s, targetID)
	if err != nil {
		return out
	}
	okInt := intOf(row, "ok")
	out["health"] = "ok"
	if okInt != 1 {
		out["health"] = "failed"
	}
	out["check_type"] = strOf(row, "check_type")
	out["ok"] = okInt == 1
	out["latency_ms"] = intOf(row, "latency_ms")
	out["status_code"] = intOf(row, "status_code")
	out["error_message"] = TruncRunes(strOf(row, "error_message"), 120)
	out["checked_at"] = strOf(row, "checked_at")
	return out
}
