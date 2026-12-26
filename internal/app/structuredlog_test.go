package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aiapigo/internal/config"
	"aiapigo/internal/observability"
)

// newStructuredTestApp 造一个只有 RuntimeDir 与内存缓存的最小 App（不连 DB）
func newStructuredTestApp(t *testing.T) (*App, string) {
	t.Helper()
	dir := t.TempDir()
	a := &App{
		Cfg: &config.Config{RuntimeDir: dir},
		l1:  newTTLCache(),
		loc: time.UTC,
	}
	return a, dir
}

// structuredLogPath 当天结构化日志文件路径
func structuredLogPath(dir string) string {
	return filepath.Join(dir, "logs", "app-"+time.Now().UTC().Format("2006-01-02")+".log")
}

// readStructuredLines 读当天结构化日志并拆成非空行
func readStructuredLines(t *testing.T, dir string) []string {
	t.Helper()
	raw, err := os.ReadFile(structuredLogPath(dir))
	if err != nil {
		t.Fatalf("读取结构化日志失败：%v", err)
	}
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

// TestStructuredLogFormatAndRequestID 单行合法 JSON、按天文件名、ctx 带 request_id
func TestStructuredLogFormatAndRequestID(t *testing.T) {
	a, dir := newStructuredTestApp(t)
	ctx := observability.WithRequestID(context.Background(), "req-abcdef12")
	a.StructuredLog(ctx, "info", "scheduler", "retry", map[string]any{
		"model":     "gpt-4o",
		"source_id": 7,
		"user_id":   3,
		"key_id":    9,
		"attempt":   2,
	})
	lines := readStructuredLines(t, dir)
	if len(lines) != 1 {
		t.Fatalf("期望 1 行，实际 %d 行", len(lines))
	}
	var e structuredLogEntry
	if err := json.Unmarshal([]byte(lines[0]), &e); err != nil {
		t.Fatalf("不是合法 JSON：%v，行=%s", err, lines[0])
	}
	if e.Level != "info" || e.Component != "scheduler" || e.Event != "retry" {
		t.Fatalf("基础字段不符：%+v", e)
	}
	if e.RequestID != "req-abcdef12" {
		t.Fatalf("request_id 未从 ctx 带入：%q", e.RequestID)
	}
	if e.Model != "gpt-4o" || e.SourceID != 7 || e.UserID != 3 || e.KeyID != 9 {
		t.Fatalf("维度提升不符：%+v", e)
	}
	if _, err := time.Parse(time.RFC3339, e.Time); err != nil {
		t.Fatalf("time 不是 RFC3339：%q", e.Time)
	}
	if _, ok := e.Fields["model"]; ok {
		t.Fatalf("提升后的维度不应重复留在 fields")
	}
	if e.Fields["attempt"] == nil {
		t.Fatalf("其余字段应保留在 fields")
	}
}

// TestStructuredLogLevelFilter 级别过滤与非法级别/阈值回落
func TestStructuredLogLevelFilter(t *testing.T) {
	a, dir := newStructuredTestApp(t)
	a.l1.set("setting:"+SettingStructuredLogLevel, "warn", time.Minute)
	a.StructuredLog(context.Background(), "info", "system", "skip_me", nil)
	a.StructuredLog(context.Background(), "debug", "system", "skip_debug", nil)
	a.StructuredLog(context.Background(), "error", "system", "keep_error", nil)
	lines := readStructuredLines(t, dir)
	if len(lines) != 1 || !strings.Contains(lines[0], "keep_error") {
		t.Fatalf("级别过滤不符：%v", lines)
	}
	// 非法阈值按 info：debug 丢弃、非法级别按 info 保留
	a.l1.set("setting:"+SettingStructuredLogLevel, "bogus", time.Minute)
	a.StructuredLog(context.Background(), "debug", "system", "drop_debug", nil)
	a.StructuredLog(context.Background(), "nonsense", "system", "keep_info", nil)
	lines = readStructuredLines(t, dir)
	if len(lines) != 2 || !strings.Contains(lines[1], "keep_info") {
		t.Fatalf("非法阈值/非法级别回落不符：%v", lines)
	}
}

// TestStructuredLogRedactSensitiveKeys 敏感键整值替换
func TestStructuredLogRedactSensitiveKeys(t *testing.T) {
	a, dir := newStructuredTestApp(t)
	a.StructuredLog(context.Background(), "info", "security", "auth_fail", map[string]any{
		"api_key":       "sk-abcdef1234567890",
		"authorization": "Bearer tok_1234567890",
		"password":      "p@ssw0rd",
		"token":         "tok-xyz",
		"secret":        "s3cr3t",
		"cookie":        "sid=abc",
		"x-api-key":     "sk-other",
		"note":          "普通文本 sk-abcdef1234567890",
	})
	line := readStructuredLines(t, dir)[0]
	var e structuredLogEntry
	if err := json.Unmarshal([]byte(line), &e); err != nil {
		t.Fatalf("非法 JSON：%v", err)
	}
	for _, k := range []string{"api_key", "authorization", "password", "token", "secret", "cookie", "x-api-key"} {
		if e.Fields[k] != RedactedPlaceholder {
			t.Fatalf("键 %s 未脱敏：%v", k, e.Fields[k])
		}
	}
	if strings.Contains(line, "p@ssw0rd") || strings.Contains(line, "sk-abcdef1234567890") {
		t.Fatalf("日志出现明文敏感值：%s", line)
	}
}

// TestStructuredLogControlCharsSingleLine 控制字符转义，不产生额外行
func TestStructuredLogControlCharsSingleLine(t *testing.T) {
	a, dir := newStructuredTestApp(t)
	a.StructuredLog(context.Background(), "warn", "upstream", "bad\nline", map[string]any{
		"detail": "第一行\n第二行\r\n\x1b[31m红",
	})
	raw, err := os.ReadFile(structuredLogPath(dir))
	if err != nil {
		t.Fatalf("读取失败：%v", err)
	}
	if n := strings.Count(string(raw), "\n"); n != 1 {
		t.Fatalf("应只有 1 个换行，实际 %d：%q", n, string(raw))
	}
	var e structuredLogEntry
	if err := json.Unmarshal([]byte(strings.TrimRight(string(raw), "\n")), &e); err != nil {
		t.Fatalf("非法 JSON：%v", err)
	}
	if strings.Contains(e.Event, "\n") {
		t.Fatalf("event 未清洗换行：%q", e.Event)
	}
	if d, ok := e.Fields["detail"].(string); !ok || strings.ContainsAny(d, "\n\r") {
		t.Fatalf("detail 未清洗控制字符：%q", e.Fields["detail"])
	}
}

// TestStructuredLogUnknownComponentAndNilSafe 未知 component 归一与 nil App 安全
func TestStructuredLogUnknownComponentAndNilSafe(t *testing.T) {
	var nilApp *App
	nilApp.StructuredLog(context.Background(), "error", "request", "nil_app", nil)
	(&App{}).StructuredLog(context.Background(), "error", "request", "nil_cfg", nil)
	(&App{Cfg: &config.Config{}}).StructuredLog(context.Background(), "error", "request", "empty_dir", nil)

	a, dir := newStructuredTestApp(t)
	a.StructuredLog(context.Background(), "info", "weird_component", "unknown_comp", nil)
	line := readStructuredLines(t, dir)[0]
	var e structuredLogEntry
	if err := json.Unmarshal([]byte(line), &e); err != nil {
		t.Fatalf("非法 JSON：%v", err)
	}
	if e.Component != "system" {
		t.Fatalf("未知 component 应归一为 system，实际 %q", e.Component)
	}
}

// TestLogRequestStructuredBridge 桥接：request_done、短字段、不落错误原文
func TestLogRequestStructuredBridge(t *testing.T) {
	a, dir := newStructuredTestApp(t)
	uid := 42
	a.LogRequestStructured(LogParams{
		Client:      &Client{KeyID: 11, UserID: &uid},
		Source:      map[string]any{"id": 5},
		Model:       "claude-x",
		Protocol:    "anthropic",
		HTTP:        502,
		MS:          321,
		Error:       "Post \"https://up.example.com/v1?key=sk-secret123456\": timeout",
		ErrorSource: ErrSourceUpstream,
		RequestID:   "req-bridge01",
	})
	line := readStructuredLines(t, dir)[0]
	if strings.Contains(line, "sk-secret123456") || strings.Contains(line, "up.example.com") {
		t.Fatalf("错误原文泄漏：%s", line)
	}
	var e structuredLogEntry
	if err := json.Unmarshal([]byte(line), &e); err != nil {
		t.Fatalf("非法 JSON：%v", err)
	}
	if e.Component != "request" || e.Event != "request_done" || e.RequestID != "req-bridge01" {
		t.Fatalf("桥接基础字段不符：%+v", e)
	}
	if e.Model != "claude-x" || e.SourceID != 5 || e.KeyID != 11 || e.UserID != 42 {
		t.Fatalf("维度不符：%+v", e)
	}
	if e.Fields["status"] == nil || e.Fields["duration_ms"] == nil || e.Fields["protocol"] != "anthropic" {
		t.Fatalf("摘要字段缺失：%v", e.Fields)
	}
	if _, ok := e.Fields["error_reason"]; !ok {
		t.Fatalf("失败请求应有 error_reason：%v", e.Fields)
	}
}
