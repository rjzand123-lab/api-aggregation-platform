// 自动探测的全局开关、失败冷却与可视化记录（2026-12-19）。
package app

import (
	"log"
	"sync"
	"time"
)

// autoProbeSettingKey 自动探测总开关（settings 表，0=关闭 默认，1=开启）。
const autoProbeSettingKey = "auto_probe_enabled"

// AutoProbeEnabled 后台是否允许自动探测；未配置时默认关闭，避免持续消耗上游额度。
func (a *App) AutoProbeEnabled() bool {
	return a.SettingInt(autoProbeSettingKey, 0) == 1
}

// ProbeLogEntry 一条自动探测记录
type ProbeLogEntry struct {
	Kind       string
	SourceID   int
	SourceName string
	Model      string
	OK         bool
	Tokens     int
	Steps      int
	Note       string
}

// RecordProbeLog 写入一条探测记录；失败只打日志，不影响探测流程。
func (a *App) RecordProbeLog(e ProbeLogEntry) {
	if a == nil || a.DB == nil {
		return
	}
	ok := 0
	if e.OK {
		ok = 1
	}
	_, _, err := a.DB.Exec(
		`INSERT INTO probe_logs (kind, source_id, source_name, model, ok, tokens, steps, note, created_at)
		 VALUES (?,?,?,?,?,?,?,?,NOW())`,
		TruncRunes(e.Kind, 32), e.SourceID, TruncRunes(e.SourceName, 100),
		TruncRunes(e.Model, 191), ok, e.Tokens, e.Steps, TruncRunes(e.Note, 255))
	if err != nil {
		log.Printf("[probe-log] 写入探测日志失败（不影响探测）：kind=%s source=%d model=%s: %v",
			e.Kind, e.SourceID, e.Model, err)
	}
}

// PurgeExpiredProbeLogs 删除 30 天前的探测记录，返回删除行数。
func (a *App) PurgeExpiredProbeLogs() int {
	if a.DB == nil {
		return 0
	}
	cutoff := a.Now().AddDate(0, 0, -30).Format("2006-01-02 15:04:05")
	n, _, err := a.DB.Exec("DELETE FROM probe_logs WHERE created_at < ?", cutoff)
	if err != nil {
		log.Printf("探测日志过期清理失败：%v", err)
		return 0
	}
	return int(n)
}

// probeCooldownEntry 单个探测对象的失败状态
type probeCooldownEntry struct {
	attempts int
	nextAt   time.Time
}

var (
	probeCooldownMu  sync.Mutex
	probeCooldownMap = map[string]*probeCooldownEntry{}
)

// probeCooldownKey 冷却状态的键（探测类型 + 源 + 模型）
func probeCooldownKey(kind string, sourceID int, model string) string {
	return kind + "|" + Itoa(sourceID) + "|" + model
}

// probeCooldownDuration 失败后的等待时长：30 分钟起，逐次翻倍，封顶 24 小时。
func probeCooldownDuration(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	if attempts > 10 {
		attempts = 10
	}
	d := 30 * time.Minute * time.Duration(1<<(attempts-1))
	if d > 24*time.Hour {
		d = 24 * time.Hour
	}
	return d
}

// probeInCooldown 该对象是否仍在失败冷却期（自动探测据此跳过，避免每分钟重试）。
func probeInCooldown(key string) bool {
	probeCooldownMu.Lock()
	defer probeCooldownMu.Unlock()
	e := probeCooldownMap[key]
	return e != nil && time.Now().Before(e.nextAt)
}

// probeMarkFailure 记录一次失败并推迟下一次允许探测的时间。
func probeMarkFailure(key string) {
	probeCooldownMu.Lock()
	defer probeCooldownMu.Unlock()
	e := probeCooldownMap[key]
	if e == nil {
		e = &probeCooldownEntry{}
		probeCooldownMap[key] = e
	}
	e.attempts++
	e.nextAt = time.Now().Add(probeCooldownDuration(e.attempts))
}

// probeMarkSuccess 探测成功后清除失败状态。
func probeMarkSuccess(key string) {
	probeCooldownMu.Lock()
	defer probeCooldownMu.Unlock()
	delete(probeCooldownMap, key)
}
