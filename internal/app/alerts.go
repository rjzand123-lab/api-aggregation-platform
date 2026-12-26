// 阶段 8 T8.14：告警规则评估、触发/去重/冷却/恢复与查询（alerts / alert_rules）。
package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 告警状态取值（alerts.status）
const (
	AlertStatusFiring   = 0
	AlertStatusAck      = 1
	AlertStatusResolved = 2
)

// alertEvalEnabledKey 告警评估开关（settings，默认 0=关闭）
const alertEvalEnabledKey = "alert_eval_enabled"

// alertMaxListLimit 告警列表单页上限
const alertMaxListLimit = 200

// alertMetricWhitelist 规则 metric 白名单（防脏值拼出不可预期语义）
var alertMetricWhitelist = map[string]bool{
	"error_rate": true, "p95_ms": true, "avg_ms": true, "ttft_ms": true,
	"total_requests": true, "provider_fail_rate": true, "payload_degraded": true,
}

// alertOperatorWhitelist 规则 operator 白名单
var alertOperatorWhitelist = map[string]bool{"gt": true, "gte": true, "lt": true, "lte": true}

// EvalOperator 阈值比较：未知 operator 一律 false（不触发）。
func EvalOperator(op string, value, threshold float64) bool {
	switch op {
	case "gt":
		return value > threshold
	case "gte":
		return value >= threshold
	case "lt":
		return value < threshold
	case "lte":
		return value <= threshold
	}
	return false
}

// AlertFingerprint 规则+维度指纹（去重/恢复用）。
func AlertFingerprint(ruleID int, dimension string) string {
	sum := sha256.Sum256([]byte(strconv.Itoa(ruleID) + "|" + strings.TrimSpace(dimension)))
	return hex.EncodeToString(sum[:8])
}

// alertForTracker 进程内「持续满足 for_sec」计时器（按指纹记录首次满足时刻）。
type alertForTracker struct {
	mu    sync.Mutex
	since map[string]time.Time
}

func (t *alertForTracker) satisfied(fp string, now time.Time, forSec int) bool {
	if forSec <= 0 {
		return true
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.since == nil {
		t.since = make(map[string]time.Time)
	}
	first, ok := t.since[fp]
	if !ok {
		t.since[fp] = now
		first = now
	}
	return now.Sub(first) >= time.Duration(forSec)*time.Second
}

func (t *alertForTracker) clear(fp string) {
	t.mu.Lock()
	delete(t.since, fp)
	t.mu.Unlock()
}

// alertTracker 包级评估器状态（同进程单实例，无需持久化：重启最多重新计一次 for_sec）
var alertTracker = &alertForTracker{}

// alertRule 规则行的强类型视图（纯值，便于单测）。
type alertRule struct {
	ID          int
	Name        string
	Metric      string
	Dimension   string
	Operator    string
	Threshold   float64
	WindowSec   int
	ForSec      int
	Severity    int
	Enabled     int
	CooldownSec int
}

// alertIntOf / alertStrOf / alertFloatOf 宽松取行值（DB 行与 JSON 输入共用）
func alertIntOf(m map[string]any, k string, def int) int {
	if m == nil {
		return def
	}
	switch v := m[k].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case uint64:
		return int(v)
	case float64:
		return int(v)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return def
}

func alertStrOf(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	switch v := m[k].(type) {
	case string:
		return v
	case []byte:
		return string(v)
	}
	return ""
}

func alertFloatOf(m map[string]any, k string, def float64) float64 {
	if m == nil {
		return def
	}
	switch v := m[k].(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return f
		}
	case []byte:
		if f, err := strconv.ParseFloat(strings.TrimSpace(string(v)), 64); err == nil {
			return f
		}
	}
	return def
}

// clampAlertInt 取值越界时回退默认值（与配置钳制同口径）。
func clampAlertInt(v, lo, hi, def int) int {
	if v < lo || v > hi {
		return def
	}
	return v
}

// parseAlertRuleInput 校验并钳制规则输入（纯函数，不碰 DB）。
func parseAlertRuleInput(input map[string]any) (alertRule, error) {
	var rl alertRule
	rl.ID = alertIntOf(input, "id", 0)
	rl.Name = strings.TrimSpace(alertStrOf(input, "name"))
	if rl.Name == "" || len(rl.Name) > 100 {
		return rl, errors.New("规则名称必填且不超过 100 字符")
	}
	rl.Metric = strings.TrimSpace(alertStrOf(input, "metric"))
	if !alertMetricWhitelist[rl.Metric] {
		return rl, errors.New("不支持的指标 metric")
	}
	rl.Operator = strings.TrimSpace(alertStrOf(input, "operator"))
	if !alertOperatorWhitelist[rl.Operator] {
		return rl, errors.New("不支持的比较符 operator")
	}
	rl.Threshold = alertFloatOf(input, "threshold", math.NaN())
	if math.IsNaN(rl.Threshold) || math.IsInf(rl.Threshold, 0) {
		return rl, errors.New("阈值 threshold 非法")
	}
	dim := strings.TrimSpace(alertStrOf(input, "dimension"))
	if dim != "" {
		var tmp map[string]any
		if json.Unmarshal([]byte(dim), &tmp) != nil {
			return rl, errors.New("dimension 必须是 JSON 对象")
		}
	} else {
		dim = "{}"
	}
	if len(dim) > 128 {
		return rl, errors.New("dimension 过长")
	}
	rl.Dimension = dim
	rl.WindowSec = clampAlertInt(alertIntOf(input, "window_sec", 300), 10, 86400, 300)
	rl.ForSec = clampAlertInt(alertIntOf(input, "for_sec", 60), 0, 3600, 60)
	rl.Severity = clampAlertInt(alertIntOf(input, "severity", 2), 1, 3, 2)
	rl.Enabled = clampAlertInt(alertIntOf(input, "enabled", 1), 0, 1, 1)
	rl.CooldownSec = clampAlertInt(alertIntOf(input, "cooldown_sec", 600), 0, 86400, 600)
	return rl, nil
}

// parseAlertDimension 解析规则维度 JSON（非法值视为空维度）。
func parseAlertDimension(raw string) map[string]any {
	out := map[string]any{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	if json.Unmarshal([]byte(raw), &out) != nil {
		return map[string]any{}
	}
	return out
}

// EvaluateAlerts 评估全部启用规则：触发/更新/冷却抑制/恢复；返回本次触发与恢复条数。
func (a *App) EvaluateAlerts(now time.Time) (int, int) {
	if a == nil || a.DB == nil {
		return 0, 0
	}
	rules, err := a.alertEnabledRules()
	if err != nil {
		log.Printf("[alerts] 读取告警规则失败，跳过评估：%v", err)
		return 0, 0
	}
	fired, resolved := 0, 0
	for _, rl := range rules {
		fp := AlertFingerprint(rl.ID, rl.Dimension)
		val, ok := a.alertMetricValue(rl, now)
		satisfied := ok && EvalOperator(rl.Operator, val, rl.Threshold)
		if !satisfied {
			alertTracker.clear(fp)
			n, _ := a.resolveAlert(fp, now)
			resolved += n
			continue
		}
		if !alertTracker.satisfied(fp, now, rl.ForSec) {
			continue
		}
		if a.activeAlertExists(fp) {
			a.updateActiveAlert(fp, val)
			continue
		}
		if a.inAlertCooldown(fp, rl.CooldownSec, now) {
			continue
		}
		if serr := a.insertAlert(rl, fp, val, now); serr == nil {
			fired++
		}
	}
	return fired, resolved
}

func (a *App) alertEnabledRules() ([]alertRule, error) {
	rows, err := a.DB.Query(
		"SELECT id, name, metric, dimension, operator, threshold, window_sec, for_sec, severity, enabled, cooldown_sec " +
			"FROM alert_rules WHERE enabled = 1 ORDER BY id")
	if err != nil {
		return nil, err
	}
	out := make([]alertRule, 0, len(rows))
	for _, m := range rows {
		out = append(out, alertRule{
			ID:          alertIntOf(m, "id", 0),
			Name:        alertStrOf(m, "name"),
			Metric:      alertStrOf(m, "metric"),
			Dimension:   alertStrOf(m, "dimension"),
			Operator:    alertStrOf(m, "operator"),
			Threshold:   alertFloatOf(m, "threshold", 0),
			WindowSec:   alertIntOf(m, "window_sec", 300),
			ForSec:      alertIntOf(m, "for_sec", 60),
			Severity:    alertIntOf(m, "severity", 2),
			Enabled:     alertIntOf(m, "enabled", 1),
			CooldownSec: alertIntOf(m, "cooldown_sec", 600),
		})
	}
	return out, nil
}

// alertMetricValue 按规则口径从 metrics_minute 聚合出当前值；total=0 视为无数据不评估。
func (a *App) alertMetricValue(rl alertRule, now time.Time) (float64, bool) {
	if rl.Metric == "payload_degraded" {
		if a.PayloadAlertGet() != nil {
			return 1, true
		}
		return 0, true
	}
	win := rl.WindowSec
	if win <= 0 {
		win = 300
	}
	from := now.Add(-time.Duration(win) * time.Second)
	where := "minute >= ? AND minute <= ?"
	args := []any{from.Format("2006-01-02 15:04:05"), now.Format("2006-01-02 15:04:05")}
	dim := parseAlertDimension(rl.Dimension)
	if sid := alertIntOf(dim, "source_id", 0); sid > 0 {
		where += " AND source_id = ?"
		args = append(args, sid)
	}
	if mid := alertStrOf(dim, "model"); mid != "" {
		where += " AND model = ?"
		args = append(args, mid)
	}
	if kid := alertIntOf(dim, "source_key_id", 0); kid > 0 {
		where += " AND source_key_id = ?"
		args = append(args, kid)
	}
	if uid := alertIntOf(dim, "user_id", 0); uid > 0 {
		where += " AND user_id = ?"
		args = append(args, uid)
	}
	rows, err := a.DB.Query(
		"SELECT total, fail, latency_sum_ms, ttft_sum_ms, ttft_count, histogram FROM metrics_minute WHERE "+where, args...)
	if err != nil {
		return 0, false
	}
	var total, failCnt, latSum, ttftSum, ttftCnt int64
	var hist Histogram
	for _, m := range rows {
		total += int64(alertIntOf(m, "total", 0))
		failCnt += int64(alertIntOf(m, "fail", 0))
		latSum += int64(alertIntOf(m, "latency_sum_ms", 0))
		ttftSum += int64(alertIntOf(m, "ttft_sum_ms", 0))
		ttftCnt += int64(alertIntOf(m, "ttft_count", 0))
		if hs := alertStrOf(m, "histogram"); hs != "" {
			hist.Merge(UnmarshalHistogram(hs))
		}
	}
	if total <= 0 {
		return 0, false
	}
	switch rl.Metric {
	case "error_rate", "provider_fail_rate":
		return float64(failCnt) / float64(total), true
	case "avg_ms":
		return float64(latSum) / float64(total), true
	case "p95_ms":
		if hist.Total() <= 0 {
			return 0, false
		}
		return Percentile(hist, 95), true
	case "ttft_ms":
		if ttftCnt <= 0 {
			return 0, false
		}
		return float64(ttftSum) / float64(ttftCnt), true
	case "total_requests":
		return float64(total), true
	}
	return 0, false
}

func (a *App) activeAlertExists(fp string) bool {
	row, err := a.DB.QueryRow("SELECT id FROM alerts WHERE fingerprint = ? AND status IN (?, ?) LIMIT 1",
		fp, AlertStatusFiring, AlertStatusAck)
	return err == nil && row != nil
}

func (a *App) updateActiveAlert(fp string, val float64) {
	_, _, _ = a.DB.Exec("UPDATE alerts SET value = ? WHERE fingerprint = ? AND status IN (?, ?)",
		val, fp, AlertStatusFiring, AlertStatusAck)
}

func (a *App) inAlertCooldown(fp string, cooldownSec int, now time.Time) bool {
	if cooldownSec <= 0 {
		return false
	}
	row, err := a.DB.QueryRow("SELECT fired_at FROM alerts WHERE fingerprint = ? ORDER BY id DESC LIMIT 1", fp)
	if err != nil || row == nil {
		return false
	}
	t, perr := a.ParseLocal(alertStrOf(row, "fired_at"))
	if perr != nil {
		return false
	}
	return now.Sub(t) < time.Duration(cooldownSec)*time.Second
}

func (a *App) insertAlert(rl alertRule, fp string, val float64, now time.Time) error {
	detail, _ := json.Marshal(map[string]any{
		"rule": rl.Name, "metric": rl.Metric, "operator": rl.Operator, "value": val, "threshold": rl.Threshold,
	})
	summary := rl.Name + " 触发：" + rl.Metric + "=" + strconv.FormatFloat(val, 'f', 4, 64)
	summary = TruncRunes(summary, 250)
	_, _, err := a.DB.Exec(
		"INSERT INTO alerts (rule_id, fingerprint, status, severity, value, threshold, summary, detail, fired_at) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		rl.ID, fp, AlertStatusFiring, rl.Severity, val, rl.Threshold, summary, string(detail),
		now.Format("2006-01-02 15:04:05"))
	return err
}

func (a *App) resolveAlert(fp string, now time.Time) (int, error) {
	_, n, err := a.DB.Exec(
		"UPDATE alerts SET status = ?, resolved_at = ? WHERE fingerprint = ? AND status IN (?, ?)",
		AlertStatusResolved, now.Format("2006-01-02 15:04:05"), fp, AlertStatusFiring, AlertStatusAck)
	return int(n), err
}

// AlertAck 确认一条告警（仅 firing 可确认；已确认/已恢复返回错误）。
func (a *App) AlertAck(id, adminID int) error {
	if a == nil || a.DB == nil {
		return errors.New("数据库不可用")
	}
	if id <= 0 {
		return errors.New("告警 id 非法")
	}
	_, n, err := a.DB.Exec(
		"UPDATE alerts SET status = ?, acked_by = ?, acked_at = ? WHERE id = ? AND status = ?",
		AlertStatusAck, adminID, a.Now().Format("2006-01-02 15:04:05"), id, AlertStatusFiring)
	if err != nil {
		return err
	}
	if n == 0 {
		return errors.New("告警不存在或已确认/已恢复")
	}
	return nil
}

// AlertsList 分页查询告警；status<0 表示不过滤。
func (a *App) AlertsList(status, limit, offset int) ([]map[string]any, int, error) {
	if a == nil || a.DB == nil {
		return []map[string]any{}, 0, nil
	}
	limit = clampAlertInt(limit, 1, alertMaxListLimit, 50)
	if offset < 0 {
		offset = 0
	}
	where := "1=1"
	args := []any{}
	if status >= 0 && status <= 2 {
		where = "status = ?"
		args = append(args, status)
	}
	total := 0
	if row, err := a.DB.QueryRow("SELECT COUNT(*) c FROM alerts WHERE "+where, args...); err == nil && row != nil {
		total = alertIntOf(row, "c", 0)
	}
	qargs := append(append([]any{}, args...), limit, offset)
	rows, err := a.DB.Query(
		"SELECT id, rule_id, fingerprint, status, severity, value, threshold, summary, detail, sample_request_id, "+
			"fired_at, acked_by, acked_at, resolved_at, created_at FROM alerts WHERE "+where+
			" ORDER BY id DESC LIMIT ? OFFSET ?", qargs...)
	if err != nil {
		return []map[string]any{}, total, err
	}
	return rows, total, nil
}

// AlertRulesList 全部告警规则（只读，含已禁用）。
func (a *App) AlertRulesList() ([]map[string]any, error) {
	if a == nil || a.DB == nil {
		return []map[string]any{}, nil
	}
	rows, err := a.DB.Query(
		"SELECT id, name, metric, dimension, operator, threshold, window_sec, for_sec, severity, enabled, cooldown_sec, created_at " +
			"FROM alert_rules ORDER BY id")
	if err != nil {
		return []map[string]any{}, err
	}
	return rows, nil
}

// AlertRuleSave 新建或更新一条规则（id>0 更新）；返回规则 id。
func (a *App) AlertRuleSave(input map[string]any) (int, error) {
	rl, err := parseAlertRuleInput(input)
	if err != nil {
		return 0, err
	}
	if a == nil || a.DB == nil {
		return 0, errors.New("数据库不可用")
	}
	if rl.ID > 0 {
		_, _, uerr := a.DB.Exec(
			"UPDATE alert_rules SET name = ?, metric = ?, dimension = ?, operator = ?, threshold = ?, "+
				"window_sec = ?, for_sec = ?, severity = ?, enabled = ?, cooldown_sec = ? WHERE id = ?",
			rl.Name, rl.Metric, rl.Dimension, rl.Operator, rl.Threshold,
			rl.WindowSec, rl.ForSec, rl.Severity, rl.Enabled, rl.CooldownSec, rl.ID)
		return rl.ID, uerr
	}
	_, id, ierr := a.DB.Exec(
		"INSERT INTO alert_rules (name, metric, dimension, operator, threshold, window_sec, for_sec, severity, enabled, cooldown_sec) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		rl.Name, rl.Metric, rl.Dimension, rl.Operator, rl.Threshold,
		rl.WindowSec, rl.ForSec, rl.Severity, rl.Enabled, rl.CooldownSec)
	if ierr != nil {
		return 0, ierr
	}
	return int(id), nil
}

// maybeAlertEval 巡检池挂载点：settings alert_eval_enabled=1 时评估一次规则（默认关）。
func (s *workerTasks) maybeAlertEval() {
	if s == nil || s.app == nil || s.app.DB == nil {
		return
	}
	if s.app.SettingInt(alertEvalEnabledKey, 0) != 1 {
		return
	}
	s.app.EvaluateAlerts(s.app.Now())
}
