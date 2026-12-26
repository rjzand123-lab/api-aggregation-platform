// 结构化日志（阶段 8 T8.3）：一行一个 JSON，按天落盘到 <RuntimeDir>/logs/app-YYYY-MM-DD.log。
// 脱敏复用 logsanitize.go / redact.go 的既有实现，不另起一套规则。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"aiapigo/internal/observability"
)

// 结构化日志相关 settings 键（注册表见 internal/config/registry.go）
const (
	SettingStructuredLogLevel = "structured_log_level"
	SettingLogMaxBytes        = "log_max_bytes"
)

// structuredLogFieldMaxRunes 单个字符串字段的截断上限（按 rune）
const structuredLogFieldMaxRunes = 1000

// structuredLogLevels 级别排序：debug < info < warn < error
var structuredLogLevels = map[string]int{
	"debug": 0,
	"info":  1,
	"warn":  2,
	"error": 3,
}

// structuredLogComponents component 白名单；非法值统一归 system
var structuredLogComponents = map[string]bool{
	"system":      true,
	"request":     true,
	"upstream":    true,
	"scheduler":   true,
	"billing":     true,
	"security":    true,
	"admin_audit": true,
	"worker":      true,
}

// structuredLogEntry 单行 JSON 的字段顺序（与 p8-observability §4.2 一致）
type structuredLogEntry struct {
	Time      string         `json:"time"`
	Level     string         `json:"level"`
	Component string         `json:"component"`
	RequestID string         `json:"request_id"`
	UserID    int            `json:"user_id"`
	KeyID     int            `json:"key_id"`
	Model     string         `json:"model"`
	SourceID  int            `json:"source_id"`
	Event     string         `json:"event"`
	Fields    map[string]any `json:"fields"`
}

// structuredLogState 文件写入锁与告警去重状态（按日志目录维度）
type structuredLogState struct {
	mu        sync.Mutex
	warnedDay map[string]string // dir -> 已提示「达到上限」的日期
	failDir   map[string]bool   // dir -> 已提示过「写入失败」
}

var structuredLogFiles = &structuredLogState{
	warnedDay: map[string]string{},
	failDir:   map[string]bool{},
}

// StructuredLog 写一条结构化日志。
// level 非法按 info；component 非法归 system；低于 settings 阈值直接丢弃。
// App / Cfg 为 nil 或 RuntimeDir 为空时安全返回。
func (a *App) StructuredLog(ctx context.Context, level, component, event string, fields map[string]any) {
	if a == nil || a.Cfg == nil || a.Cfg.RuntimeDir == "" {
		return
	}
	lv := normalizeStructuredLogLevel(level)
	threshold := normalizeStructuredLogLevel(a.SettingGet(SettingStructuredLogLevel, "info"))
	if structuredLogLevels[lv] < structuredLogLevels[threshold] {
		return
	}
	comp := strings.ToLower(strings.TrimSpace(component))
	if !structuredLogComponents[comp] {
		comp = "system"
	}
	clean := sanitizeStructuredFields(fields)
	entry := structuredLogEntry{
		Time:      a.Now().Format(time.RFC3339),
		Level:     lv,
		Component: comp,
		RequestID: SanitizeLogText(observability.RequestIDFrom(ctx), 64),
		Event:     SanitizeLogText(event, 200),
		Fields:    clean,
	}
	// 常用维度从 fields 提升到顶层列，fields 里不再重复
	liftStructuredDimension(&entry)
	line, ok := encodeStructuredLogLine(entry)
	if !ok {
		return
	}
	a.writeStructuredLogLine(line)
}

// normalizeStructuredLogLevel 统一级别小写；未知值按 info
func normalizeStructuredLogLevel(s string) string {
	l := strings.ToLower(strings.TrimSpace(s))
	if _, ok := structuredLogLevels[l]; ok {
		return l
	}
	return "info"
}

// sanitizeStructuredFields 对字段做键名清洗、敏感键整值替换、字符串截断转义
func sanitizeStructuredFields(fields map[string]any) map[string]any {
	out := make(map[string]any, len(fields))
	for k, v := range fields {
		key := SanitizeLogText(k, 64)
		if key == "" {
			continue
		}
		if isRedactJSONKey(k) {
			out[key] = RedactedPlaceholder
			continue
		}
		out[key] = sanitizeStructuredValue(v)
	}
	return out
}

// sanitizeStructuredValue 递归清洗字段值；字符串过 SanitizeLogText 保证单行
func sanitizeStructuredValue(v any) any {
	switch t := v.(type) {
	case string:
		return SanitizeLogText(t, structuredLogFieldMaxRunes)
	case map[string]any:
		return sanitizeStructuredFields(t)
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = sanitizeStructuredValue(x)
		}
		return out
	default:
		return v
	}
}

// liftStructuredDimension 把 user_id/key_id/model/source_id 从 fields 提到顶层
func liftStructuredDimension(e *structuredLogEntry) {
	if e.Fields == nil {
		return
	}
	take := func(key string) (any, bool) {
		v, ok := e.Fields[key]
		if ok {
			delete(e.Fields, key)
		}
		return v, ok
	}
	if v, ok := take("user_id"); ok {
		e.UserID = structuredIntOf(v)
	}
	if v, ok := take("key_id"); ok {
		e.KeyID = structuredIntOf(v)
	}
	if v, ok := take("source_id"); ok {
		e.SourceID = structuredIntOf(v)
	}
	if v, ok := take("model"); ok {
		e.Model = SanitizeLogText(structuredStrOf(v), 100)
	}
}

// structuredIntOf 字段值转 int（支持 int/int64/float64/string 形态）
func structuredIntOf(v any) int {
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case int32:
		return int(t)
	case float64:
		return int(t)
	case string:
		n := 0
		neg := false
		for i := 0; i < len(t); i++ {
			c := t[i]
			if i == 0 && c == '-' {
				neg = true
				continue
			}
			if c < '0' || c > '9' {
				return 0
			}
			n = n*10 + int(c-'0')
		}
		if neg {
			n = -n
		}
		return n
	default:
		return 0
	}
}

// structuredStrOf 非字符串值转短串（仅用于 model 这类短维度）
func structuredStrOf(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return ""
		}
		return string(b)
	}
}

// encodeStructuredLogLine 编码成单行紧凑 JSON（带换行符）
func encodeStructuredLogLine(e structuredLogEntry) ([]byte, bool) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(e); err != nil {
		return nil, false
	}
	return buf.Bytes(), true
}

// writeStructuredLogLine 追加写入当天文件；超上限停写并限频提示，失败只提示一次
func (a *App) writeStructuredLogLine(line []byte) {
	dir := a.structuredLogDir()
	if dir == "" {
		return
	}
	day := a.Now().Format("2006-01-02")
	path := filepath.Join(dir, "app-"+day+".log")
	maxBytes := a.SettingInt(SettingLogMaxBytes, 0)
	if maxBytes < 0 {
		maxBytes = 0
	}

	structuredLogFiles.mu.Lock()
	defer structuredLogFiles.mu.Unlock()

	if maxBytes > 0 {
		if info, err := os.Stat(path); err == nil && info.Size()+int64(len(line)) > int64(maxBytes) {
			if structuredLogFiles.warnedDay[dir] != day {
				structuredLogFiles.warnedDay[dir] = day
				log.Printf("[structuredlog] 结构化日志已达单日上限 %d 字节，当天停止写入：%s", maxBytes, path)
			}
			return
		}
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		structuredLogFailOnce(dir, err)
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		structuredLogFailOnce(dir, err)
		return
	}
	_, werr := f.Write(line)
	cerr := f.Close()
	if werr != nil {
		structuredLogFailOnce(dir, werr)
		return
	}
	if cerr != nil {
		structuredLogFailOnce(dir, cerr)
	}
}

// structuredLogFailOnce 写入失败只提示一次，不阻断业务（调用方持有 structuredLogFiles.mu）
func structuredLogFailOnce(dir string, err error) {
	if structuredLogFiles.failDir[dir] {
		return
	}
	structuredLogFiles.failDir[dir] = true
	log.Printf("[structuredlog] 结构化日志写入失败（后续不再提示）：%v", err)
}
