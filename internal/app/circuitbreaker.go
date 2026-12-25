// 熔断器三态状态机：closed / open / half_open（Redis 为权威，表为快照）。
package app

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// CBConfig 熔断器阈值配置（来自 settings，已校验范围）。
type CBConfig struct {
	FailRate       float64
	MinRequests    int
	OpenSeconds    int
	MaxOpenSeconds int
	HalfOpenProbes int
}

// CircuitEnabled 熔断总开关（settings.dispatch_circuit_enabled，默认开）
func (a *App) CircuitEnabled() bool {
	if a == nil {
		return false
	}
	return a.SettingBool("dispatch_circuit_enabled")
}

// CBConfig 读取熔断配置（非法值回退注册表默认值）
func (a *App) CBConfig() CBConfig {
	cfg := CBConfig{
		FailRate:       defaultCBFailRate,
		MinRequests:    10,
		OpenSeconds:    30,
		MaxOpenSeconds: 600,
		HalfOpenProbes: 1,
	}
	if a == nil {
		return cfg
	}
	if raw := strings.TrimSpace(a.SettingGet("cb_fail_rate", "")); raw != "" {
		if f, err := strconv.ParseFloat(raw, 64); err == nil && f >= 0 && f <= 1 {
			cfg.FailRate = f
		}
	}
	if n := a.SettingIntBounded("cb_min_requests"); n > 0 {
		cfg.MinRequests = n
	}
	if n := a.SettingIntBounded("cb_open_seconds"); n > 0 {
		cfg.OpenSeconds = n
	}
	if n := a.SettingIntBounded("cb_open_max_seconds"); n > 0 {
		cfg.MaxOpenSeconds = n
	}
	if cfg.MaxOpenSeconds < cfg.OpenSeconds {
		cfg.MaxOpenSeconds = cfg.OpenSeconds
	}
	if n := a.SettingIntBounded("cb_half_open_probes"); n > 0 {
		cfg.HalfOpenProbes = n
	}
	return cfg
}

// CircuitAllow 候选阶段调用：该目标当前是否允许放行。
//
// open 且未到 open_until → false；到期转 half_open 并原子抢占探测名额；
// closed / 手动恢复 / Redis 不可用 → true（不因熔断设施故障堵全站）。
func (a *App) CircuitAllow(scope string, targetID int) bool {
	scope, targetID = normalizeCBScope(scope, targetID)
	if targetID <= 0 || !a.CircuitEnabled() || a.Redis == nil {
		return true
	}
	st, ok := a.cbLoad(scope, targetID)
	if !ok {
		return true
	}
	if st.ManualOverride == 1 {
		return true
	}
	now := time.Now().Unix()
	switch st.State {
	case cbStateOpen:
		if now < st.OpenUntil {
			return false
		}
		// 到期转半开：清探测计数后重新放行 cb_half_open_probes 个探测
		a.cbDeleteProbeKey(scope, targetID)
		st.State = cbStateHalfOpen
		st.OpenUntil = 0
		a.cbSave(scope, targetID, st)
		return a.cbClaimProbe(scope, targetID)
	case cbStateHalfOpen:
		return a.cbClaimProbe(scope, targetID)
	}
	return true
}

// CircuitRecordSuccess 记录一次成功：half_open 恢复 closed，closed 清零连续失败。
func (a *App) CircuitRecordSuccess(scope string, targetID int) {
	scope, targetID = normalizeCBScope(scope, targetID)
	if targetID <= 0 || !a.CircuitEnabled() || a.Redis == nil {
		return
	}
	if _, err := a.Redis.IncrWithTTL(cbSuccessKey(scope, targetID), cbWindowSeconds); err != nil {
		return
	}
	a.cbClearConsecutive(scope, targetID)
	st, ok := a.cbLoad(scope, targetID)
	if !ok {
		return
	}
	now := time.Now().Unix()
	switch st.State {
	case cbStateHalfOpen:
		st.State = cbStateClosed
		st.ConsecutiveFail = 0
		st.OpenedAt = 0
		st.OpenUntil = 0
		st.Backoff = 0
		st.ManualOverride = 0
		a.cbResetWindow(scope, targetID)
		a.cbDeleteProbeKey(scope, targetID)
		a.cbSave(scope, targetID, st)
		a.cbSnapshot(scope, targetID, st)
	case cbStateClosed:
		st.ConsecutiveFail = 0
		st.SuccessCount++
		if st.SuccessCount > cbMaxWindowCount {
			st.SuccessCount = cbMaxWindowCount
		}
		a.cbSave(scope, targetID, st)
		a.cbSnapshot(scope, targetID, st)
	default:
		// open 期间不因迟到的成功提前恢复
		_ = now
	}
}

// CircuitRecordFailure 记录一次失败并按阈值/连续失败触发 open。
//
// 窗口失败率：cbw 失败数 / (cbw + cbs) 成功数，样本达标才判；
// 连续失败 ≥ cbConsecutiveOpen 同样直接 open；half_open 失败 → open 且退避加倍。
func (a *App) CircuitRecordFailure(scope string, targetID int, errCode string) {
	scope, targetID = normalizeCBScope(scope, targetID)
	if targetID <= 0 || !a.CircuitEnabled() || a.Redis == nil {
		return
	}
	fail, err := a.Redis.IncrWithTTL(cbFailKey(scope, targetID), cbWindowSeconds)
	if err != nil {
		return
	}
	success := int64(0)
	if v, err := a.Redis.Get(cbSuccessKey(scope, targetID)); err == nil && v != "" {
		success = int64(atoiSafe(v))
	}
	consec := 0
	if n, err := a.Redis.IncrWithTTL(cbConsecutiveKey(scope, targetID), cbWindowSeconds*60); err == nil {
		consec = int(n)
	}
	cfg := a.CBConfig()
	st, ok := a.cbLoad(scope, targetID)
	if !ok {
		st = cbState{State: cbStateClosed}
	}
	now := time.Now().Unix()
	wasHalfOpen := st.State == cbStateHalfOpen
	switch st.State {
	case cbStateOpen, cbStateHalfOpen:
		if !wasHalfOpen && now < st.OpenUntil {
			return // open 期间重复失败不延长
		}
	case cbStateClosed:
		if st.ManualOverride == 1 {
			// 手动恢复后清零观察：不因历史计数立刻重新打开
			a.cbResetWindow(scope, targetID)
			a.cbClearConsecutive(scope, targetID)
			fail = 1
			success = 0
			consec = 1
		}
	default:
		st.State = cbStateClosed
	}
	samples := fail + success
	rate := 0.0
	if samples > 0 {
		rate = float64(fail) / float64(samples)
	}
	shouldOpen := wasHalfOpen ||
		(samples >= int64(cfg.MinRequests) && rate >= cfg.FailRate) ||
		consec >= cbConsecutiveOpen
	if !shouldOpen {
		st.State = cbStateClosed
		st.FailCount = int(fail)
		st.SuccessCount = int(success)
		st.ConsecutiveFail = consec
		st.LastErrorCode = truncCBErr(errCode)
		st.ManualOverride = 0
		a.cbSave(scope, targetID, st)
		a.cbSnapshot(scope, targetID, st)
		return
	}
	if wasHalfOpen {
		st.Backoff = st.Backoff + 1
	}
	st.State = cbStateOpen
	st.FailCount = int(fail)
	st.SuccessCount = int(success)
	st.ConsecutiveFail = consec
	st.LastErrorCode = truncCBErr(errCode)
	st.OpenedAt = now
	st.OpenUntil = now + int64(cbOpenDuration(cfg, st.Backoff))
	st.HalfOpenProbes = 0
	st.ManualOverride = 0
	a.cbDeleteProbeKey(scope, targetID)
	a.cbSave(scope, targetID, st)
	a.cbSnapshot(scope, targetID, st)
}

// CircuitStateOf 只读查询当前状态：closed | open | half_open。
//
// open 已到期但尚未探测时返回 half_open（不修改状态）；无状态返回 closed。
func (a *App) CircuitStateOf(scope string, targetID int) string {
	scope, targetID = normalizeCBScope(scope, targetID)
	if targetID <= 0 || a.Redis == nil {
		return cbStateClosed
	}
	st, ok := a.cbLoad(scope, targetID)
	if !ok {
		return cbStateClosed
	}
	if st.ManualOverride == 1 {
		return cbStateClosed
	}
	switch st.State {
	case cbStateOpen:
		if time.Now().Unix() >= st.OpenUntil {
			return cbStateHalfOpen
		}
		return cbStateOpen
	case cbStateHalfOpen:
		return cbStateHalfOpen
	}
	return cbStateClosed
}

// CircuitManualReset 管理员手动恢复：强制 closed 并写 manual_override=1。
//
// 返回空串成功；否则为中文错误原因。下一次自动转态（如再次 open）会清除手动标记。
func (a *App) CircuitManualReset(scope string, targetID int) string {
	scope, targetID = normalizeCBScope(scope, targetID)
	if scope == "" {
		return "未知的熔断范围：仅支持 provider|channel|account"
	}
	if targetID <= 0 {
		return "目标 ID 非法"
	}
	if a.Redis == nil {
		return "Redis 不可用，无法重置熔断状态"
	}
	st := cbState{State: cbStateClosed, ManualOverride: 1}
	a.cbResetWindow(scope, targetID)
	a.cbClearConsecutive(scope, targetID)
	a.cbDeleteProbeKey(scope, targetID)
	a.cbSave(scope, targetID, st)
	a.cbSnapshot(scope, targetID, st)
	return ""
}

// cbForceOpen 按当前退避档位强制打开熔断（主动健康检查达阈值时使用）。
//
// 仅当目标尚未 open 时生效；失败计数/错误码由调用方先经 CircuitRecordFailure 记录。
func (a *App) cbForceOpen(scope string, targetID int, errCode string) {
	if targetID <= 0 || a == nil || a.Redis == nil {
		return
	}
	st, ok := a.cbLoad(scope, targetID)
	if !ok {
		st = cbState{State: cbStateClosed}
	}
	if st.State == cbStateOpen && time.Now().Unix() < st.OpenUntil {
		return
	}
	cfg := a.CBConfig()
	now := time.Now().Unix()
	if st.State == cbStateHalfOpen {
		st.Backoff++
	}
	st.State = cbStateOpen
	st.OpenedAt = now
	st.OpenUntil = now + int64(cbOpenDuration(cfg, st.Backoff))
	st.LastErrorCode = truncCBErr(errCode)
	st.ManualOverride = 0
	a.cbDeleteProbeKey(scope, targetID)
	a.cbSave(scope, targetID, st)
	a.cbSnapshot(scope, targetID, st)
}

// cbOpenDuration 计算本次 open 时长：base × 2^backoff，封顶 MaxOpenSeconds。
func cbOpenDuration(cfg CBConfig, backoff int) int {
	if backoff < 0 {
		backoff = 0
	}
	if backoff > 20 {
		backoff = 20
	}
	d := float64(cfg.OpenSeconds) * math.Pow(2, float64(backoff))
	if cfg.MaxOpenSeconds > 0 && d > float64(cfg.MaxOpenSeconds) {
		d = float64(cfg.MaxOpenSeconds)
	}
	if d < 1 {
		d = 1
	}
	return int(d)
}
