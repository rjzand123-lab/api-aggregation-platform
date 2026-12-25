// 熔断器存储层：Redis 权威状态、窗口计数与 circuit_breaker_state 表快照落痕。
package app

import (
	"encoding/json"
	"log"
	"strings"
	"sync/atomic"
	"time"
)

const (
	cbWindowSeconds   = 60
	cbConsecutiveOpen = 5
	cbMaxWindowCount  = 10000
	cbStateMinTTL     = 600
	cbProbeTTL        = 300
	cbMaxErrCodeLen   = 32
	// defaultCBFailRate cb_fail_rate 默认阈值
	defaultCBFailRate = 0.5
	// 三态取值（circuit_breaker_state.state 与 Redis JSON 的 state 字段）
	cbStateClosed   = "closed"
	cbStateOpen     = "open"
	cbStateHalfOpen = "half_open"
)

// cbSnapshotErrLogged 表不存在/DB 不可用只告警一次，避免刷屏
var cbSnapshotErrLogged atomic.Bool

// cbState 熔断器持久状态（Redis JSON）
type cbState struct {
	State           string `json:"state"`
	FailCount       int    `json:"fail_count"`
	SuccessCount    int    `json:"success_count"`
	ConsecutiveFail int    `json:"consecutive_fail"`
	LastErrorCode   string `json:"last_error_code"`
	OpenedAt        int64  `json:"opened_at"`
	OpenUntil       int64  `json:"open_until"`
	HalfOpenProbes  int    `json:"half_open_probes"`
	Backoff         int    `json:"backoff"`
	ManualOverride  int    `json:"manual_override"`
}

// normalizeCBScope 校验熔断范围；非法范围返回空串（调用方按目标 ID<=0 处理）
func normalizeCBScope(scope string, targetID int) (string, int) {
	s := strings.ToLower(strings.TrimSpace(scope))
	switch s {
	case "provider", "channel", "account":
		return s, targetID
	}
	return "", 0
}

func cbStateKey(scope string, id int) string       { return "cb:" + scope + ":" + Itoa(id) }
func cbFailKey(scope string, id int) string        { return "cbw:" + scope + ":" + Itoa(id) }
func cbSuccessKey(scope string, id int) string     { return "cbs:" + scope + ":" + Itoa(id) }
func cbConsecutiveKey(scope string, id int) string { return "cbconsec:" + scope + ":" + Itoa(id) }
func cbProbeKey(scope string, id int) string       { return "cbprobe:" + scope + ":" + Itoa(id) }

// cbLoad 读取 Redis 状态；键不存在或解析失败返回 false
func (a *App) cbLoad(scope string, id int) (cbState, bool) {
	raw, err := a.Redis.Get(cbStateKey(scope, id))
	if err != nil || raw == "" {
		return cbState{}, false
	}
	var st cbState
	if json.Unmarshal([]byte(raw), &st) != nil {
		return cbState{}, false
	}
	if st.State == "" {
		st.State = cbStateClosed
	}
	return st, true
}

// cbSave 写 Redis 状态并设置兜底 TTL
func (a *App) cbSave(scope string, id int, st cbState) {
	b, err := json.Marshal(st)
	if err != nil {
		return
	}
	ttl := cbStateMinTTL
	if st.State == cbStateOpen {
		if rem := int(st.OpenUntil - time.Now().Unix()); rem+cbWindowSeconds > ttl {
			ttl = rem + cbWindowSeconds
		}
	}
	_ = a.Redis.SetEX(cbStateKey(scope, id), ttl, string(b))
}

// cbClaimProbe 半开探测名额原子抢占：已用 < limit 则放行
func (a *App) cbClaimProbe(scope string, id int) bool {
	if a.Redis == nil {
		return true
	}
	limit := a.CBConfig().HalfOpenProbes
	script := `
local c = redis.call('INCR', KEYS[1])
if c == 1 then redis.call('EXPIRE', KEYS[1], ARGV[2]) end
if c <= tonumber(ARGV[1]) then return 1 end
return 0
`
	v, err := a.Redis.Do("EVAL", script, 1, a.Redis.Key(cbProbeKey(scope, id)), limit, cbProbeTTL)
	if err != nil {
		return true
	}
	n, _ := v.(int64)
	return n == 1
}

func (a *App) cbDeleteProbeKey(scope string, id int) {
	if a.Redis != nil {
		_, _ = a.Redis.Del(cbProbeKey(scope, id))
	}
}

func (a *App) cbResetWindow(scope string, id int) {
	if a.Redis != nil {
		_, _ = a.Redis.Del(cbFailKey(scope, id), cbSuccessKey(scope, id))
	}
}

func (a *App) cbClearConsecutive(scope string, id int) {
	if a.Redis != nil {
		_, _ = a.Redis.Del(cbConsecutiveKey(scope, id))
	}
}

func truncCBErr(code string) string {
	code = strings.TrimSpace(code)
	if len(code) > cbMaxErrCodeLen {
		code = code[:cbMaxErrCodeLen]
	}
	return code
}

// cbSnapshot 把状态落痕到 circuit_breaker_state（异步失败只告警，不影响热路径）
func (a *App) cbSnapshot(scope string, id int, st cbState) {
	if a == nil || a.DB == nil {
		return
	}
	var openedAt, openUntil any
	if st.OpenedAt > 0 {
		openedAt = time.Unix(st.OpenedAt, 0).In(a.locOrUTC()).Format("2006-01-02 15:04:05")
	}
	if st.OpenUntil > 0 {
		openUntil = time.Unix(st.OpenUntil, 0).In(a.locOrUTC()).Format("2006-01-02 15:04:05")
	}
	_, _, err := a.DB.Exec(
		`INSERT INTO circuit_breaker_state
		 (scope, target_id, state, fail_count, success_count, consecutive_fail, last_error_code,
		  opened_at, open_until, half_open_probes, manual_override)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON DUPLICATE KEY UPDATE state = VALUES(state), fail_count = VALUES(fail_count),
		  success_count = VALUES(success_count), consecutive_fail = VALUES(consecutive_fail),
		  last_error_code = VALUES(last_error_code), opened_at = VALUES(opened_at),
		  open_until = VALUES(open_until), half_open_probes = VALUES(half_open_probes),
		  manual_override = VALUES(manual_override)`,
		scope, id, st.State, st.FailCount, st.SuccessCount, st.ConsecutiveFail,
		truncCBErr(st.LastErrorCode), openedAt, openUntil, st.HalfOpenProbes, st.ManualOverride)
	if err != nil && cbSnapshotErrLogged.CompareAndSwap(false, true) {
		log.Printf("熔断快照落表失败（表未建或 DB 不可用，热路径仍以 Redis 为准）: %v", err)
	}
}

// CircuitStatusList 管理端查询某范围全部熔断状态（脱敏：无凭据，仅状态字段）
func (a *App) CircuitStatusList(scope string) []map[string]any {
	s, _ := normalizeCBScope(scope, 1)
	if s == "" || a.Redis == nil {
		return []map[string]any{}
	}
	keys, err := a.Redis.ScanAll("cb:" + s + ":*")
	if err != nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		targetStr := strings.TrimPrefix(k, "cb:"+s+":")
		id := atoiSafe(targetStr)
		if id <= 0 {
			continue
		}
		st, ok := a.cbLoad(s, id)
		if !ok {
			continue
		}
		state := st.State
		if st.ManualOverride == 1 {
			state = cbStateClosed
		} else if state == cbStateOpen && time.Now().Unix() >= st.OpenUntil {
			state = cbStateHalfOpen
		}
		item := map[string]any{
			"scope":            s,
			"target_id":        id,
			"state":            state,
			"fail_count":       st.FailCount,
			"success_count":    st.SuccessCount,
			"consecutive_fail": st.ConsecutiveFail,
			"last_error_code":  st.LastErrorCode,
			"half_open_probes": st.HalfOpenProbes,
			"backoff":          st.Backoff,
			"manual_override":  st.ManualOverride,
			"updated_at":       a.Now().Format("2006-01-02 15:04:05"),
		}
		if st.OpenedAt > 0 {
			item["opened_at"] = time.Unix(st.OpenedAt, 0).In(a.locOrUTC()).Format("2006-01-02 15:04:05")
		}
		if st.OpenUntil > 0 {
			item["open_until"] = time.Unix(st.OpenUntil, 0).In(a.locOrUTC()).Format("2006-01-02 15:04:05")
			rem := int(st.OpenUntil - time.Now().Unix())
			if rem < 0 {
				rem = 0
			}
			item["remaining"] = rem
		}
		out = append(out, item)
	}
	return out
}
