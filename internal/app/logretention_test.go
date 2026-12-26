// 阶段 8 T8.15：按类型保留策略、dry-run 与账务审计表白名单测试（不依赖 DB）。
package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"aiapigo/internal/config"
)

// TestRetentionPolicyDefaults 未配置 log_retention_days 时使用默认值。
func TestRetentionPolicyDefaults(t *testing.T) {
	a := &App{l1: newTTLCache()}
	p := a.LogRetentionPolicy()
	if p.RequestLogs != DefaultLogRetainDays || p.Payload != DefaultPayloadRetainDays ||
		p.DebugLog != DefaultDebugLogRetainDays || p.StructuredLog != DefaultStructuredRetainDays {
		t.Fatalf("默认保留天数错误：%+v", p)
	}
}

// TestRetentionPolicyParseAndClamp 合法 JSON 生效；非法 JSON 回退默认；越界按 clampRetainDays 回退。
func TestRetentionPolicyParseAndClamp(t *testing.T) {
	a := &App{l1: newTTLCache()}
	set := func(raw string) {
		a.l1.set("setting:"+SettingLogRetentionDays, raw, time.Minute)
	}
	set(`{"request_logs":3,"payload":20,"debug_log":30,"structured_log":5}`)
	p := a.LogRetentionPolicy()
	if p.RequestLogs != 3 || p.Payload != 20 || p.DebugLog != 30 || p.StructuredLog != 5 {
		t.Fatalf("按类型保留天数未生效：%+v", p)
	}
	set(`{"request_logs":0,"payload":-5,"debug_log":99999,"structured_log":3650}`)
	p = a.LogRetentionPolicy()
	if p.RequestLogs != DefaultLogRetainDays || p.Payload != DefaultLogRetainDays ||
		p.DebugLog != DefaultLogRetainDays {
		t.Fatalf("越界值应回退默认：%+v", p)
	}
	if p.StructuredLog != 3650 {
		t.Fatalf("上限 3650 应合法：%d", p.StructuredLog)
	}
	set(`{bad json`)
	p = a.LogRetentionPolicy()
	if p.RequestLogs != DefaultLogRetainDays || p.Payload != DefaultPayloadRetainDays ||
		p.DebugLog != DefaultDebugLogRetainDays || p.StructuredLog != DefaultStructuredRetainDays {
		t.Fatalf("非法 JSON 应回退默认：%+v", p)
	}
	set(`{"payload":20}`)
	p = a.LogRetentionPolicy()
	if p.Payload != 20 || p.RequestLogs != DefaultLogRetainDays || p.DebugLog != DefaultDebugLogRetainDays {
		t.Fatalf("部分字段应只覆盖对应类型：%+v", p)
	}
}

// TestProtectedAuditTables 账务与审计表必须在白名单中且被清理逻辑识别为受保护。
func TestProtectedAuditTables(t *testing.T) {
	want := []string{
		"balance_audit_logs", "admin_audit_logs", "risk_events",
		"balance_logs_v2", "ledger_entries",
	}
	got := ProtectedAuditTables()
	if len(got) != len(want) {
		t.Fatalf("白名单数量错误：%v", got)
	}
	seen := map[string]bool{}
	for _, tbl := range got {
		seen[tbl] = true
		if !isProtectedTable(tbl) {
			t.Fatalf("%s 应判定为受保护表", tbl)
		}
	}
	for _, tbl := range want {
		if !seen[tbl] {
			t.Fatalf("白名单缺少 %s", tbl)
		}
	}
	// 可清理的类型表不得进入白名单
	for _, tbl := range []string{RetentionRequestLogs, RetentionPayload, RetentionDebugLog, RetentionStructuredLog, "balance_logs"} {
		if isProtectedTable(tbl) {
			t.Fatalf("%s 不应被当成受保护表", tbl)
		}
	}
	// 返回副本：修改返回值不影响内部白名单
	got[0] = "tampered"
	if !isProtectedTable(want[0]) {
		t.Fatal("ProtectedAuditTables 返回的应是副本")
	}
}

// TestPurgeExpiredLogsDryRunShape 无 DB 时 dry-run 返回固定键集合，并按保留期统计文件数且不删除。
func TestPurgeExpiredLogsDryRunShape(t *testing.T) {
	root := t.TempDir()
	a := &App{Cfg: &config.Config{RuntimeDir: root}, l1: newTTLCache()}
	// 构造过期载荷 / 结构化日志 / debug 轮转文件
	payDir := filepath.Join(root, "logs", "payload", "2000-01-01")
	if err := os.MkdirAll(payDir, 0o700); err != nil {
		t.Fatal(err)
	}
	payFile := filepath.Join(payDir, "a.json.gz")
	if err := os.WriteFile(payFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	strFile := filepath.Join(root, "logs", "app-2000-01-01.log")
	if err := os.WriteFile(strFile, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dbgFile := filepath.Join(root, "debug.log.1")
	if err := os.WriteFile(dbgFile, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().AddDate(0, 0, -60)
	if err := os.Chtimes(dbgFile, old, old); err != nil {
		t.Fatal(err)
	}

	got := a.PurgeExpiredLogsDryRun()
	for _, k := range []string{RetentionRequestLogs, RetentionPayload, RetentionDebugLog, RetentionStructuredLog} {
		if _, ok := got[k]; !ok {
			t.Fatalf("dry-run 缺少键 %s：%v", k, got)
		}
	}
	if got[RetentionRequestLogs] != 0 {
		t.Fatalf("无 DB 时 request_logs 应为 0：%d", got[RetentionRequestLogs])
	}
	if got[RetentionPayload] != 1 || got[RetentionDebugLog] != 1 || got[RetentionStructuredLog] != 1 {
		t.Fatalf("文件统计错误：%v", got)
	}
	// dry-run 不得删除任何文件
	for _, f := range []string{payFile, strFile, dbgFile} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("dry-run 不应删除 %s：%v", f, err)
		}
	}
}
