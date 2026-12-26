// 治理迁移单测：治理表/请求 ID 列的清单登记、版本读取在无库时不 panic、指纹稳定可比。
package app

import (
	"strings"
	"testing"
)

// TestGovernanceTablesRegistered schema_migrations / config_versions 建表语句已登记到 schemaMigrationTables
func TestGovernanceTablesRegistered(t *testing.T) {
	names := map[string]bool{}
	for _, sql := range schemaMigrationTables {
		names[tableNameOfCreate(sql)] = true
	}
	for _, want := range []string{"schema_migrations", "config_versions"} {
		if !names[want] {
			t.Fatalf("schemaMigrationTables 缺少建表 %s", want)
		}
	}
}

// TestGovernanceRequestIDColumnRegistered request_logs 的 request_id 列与 idx_request_id 索引已登记
func TestGovernanceRequestIDColumnRegistered(t *testing.T) {
	foundCol := false
	for _, c := range schemaMigrationsCore {
		if c.Table == "request_logs" && c.Column == "request_id" && strings.Contains(c.DDL, "NOT NULL DEFAULT ''") {
			foundCol = true
		}
	}
	if !foundCol {
		t.Fatal("schemaMigrationsCore 缺少 request_logs.request_id NOT NULL DEFAULT ''")
	}
	foundIdx := false
	for _, idx := range schemaMigrationIndexes {
		if idx.Table == "request_logs" && idx.Name == "idx_request_id" && strings.Contains(idx.SQL, "`request_id`") {
			foundIdx = true
		}
	}
	if !foundIdx {
		t.Fatal("schemaMigrationIndexes 缺少 request_logs.idx_request_id")
	}
}

// TestSessionConfigColumnsRegistered 本次新增的密钥/渠道会话配置列已登记到迁移清单。
func TestSessionConfigColumnsRegistered(t *testing.T) {
	want := map[string]string{
		"client_keys.auto_gen_session_id":    "tinyint(4) NOT NULL DEFAULT '0'",
		"api_sources.relay_session_continue": "tinyint(4) NOT NULL DEFAULT '-1'",
	}
	for _, c := range schemaMigrationsCore {
		key := c.Table + "." + c.Column
		if ddl, ok := want[key]; ok {
			if !strings.Contains(c.DDL, ddl) {
				t.Fatalf("%s 的 DDL 不符合约定: %s", key, c.DDL)
			}
			delete(want, key)
		}
	}
	if len(want) != 0 {
		t.Fatalf("schemaMigrationsCore 缺少列: %v", want)
	}
}

// TestGovernanceChecksumStableAndDistinct 指纹稳定、不同签名不同值、含版本号
func TestGovernanceChecksumStableAndDistinct(t *testing.T) {
	a := migrationMark(schemaMigrationsCore, schemaMigrationIndexes, schemaMigrationTables)
	b := migrationMark(schemaMigrationsCore, schemaMigrationIndexes, schemaMigrationTables)
	if a != b {
		t.Fatalf("同一清单两次指纹不一致：%q vs %q", a, b)
	}
	if !strings.HasPrefix(a, Itoa(currentSchemaVersion)+":") {
		t.Fatalf("指纹应以版本号开头，实际 %q", a)
	}
	c := migrationMark(schemaMigrationsCore, schemaMigrationIndexes, schemaMigrationTables[1:])
	if a == c {
		t.Fatalf("清单变化后指纹应变化，实际都是 %q", a)
	}
}

// TestGovernanceNilDBNotPanic 无库时版本读取返回 0，写入返回错误而非 panic
func TestGovernanceNilDBNotPanic(t *testing.T) {
	a := &App{}
	if v := a.SchemaMigrationVersion(); v != 0 {
		t.Fatalf("nil DB 应返回 0，实际 %d", v)
	}
	a.recordSchemaMigration("schema_migrated", "test-sig") // 只告警不 panic
	var nilApp *App
	if v := nilApp.SchemaMigrationVersion(); v != 0 {
		t.Fatalf("nil App SchemaMigrationVersion 应返回 0，实际 %d", v)
	}
	nilApp.recordSchemaMigration("schema_migrated", "test-sig") // 只告警不 panic
	if v := ConfigVersionLatest(a, "global", ""); v != 0 {
		t.Fatalf("nil DB ConfigVersionLatest 应返回 0，实际 %d", v)
	}
	if v := ConfigVersionLatest(nil, "global", ""); v != 0 {
		t.Fatalf("nil App ConfigVersionLatest 应返回 0，实际 %d", v)
	}
	if _, err := ConfigVersionRecord(a, "global", "", "{}", "tester"); err == nil {
		t.Fatal("nil DB ConfigVersionRecord 应返回错误")
	}
	if _, err := ConfigVersionRecord(nil, "global", "", "{}", "tester"); err == nil {
		t.Fatal("nil App ConfigVersionRecord 应返回错误")
	}
	if _, err := ConfigVersionRecord(&App{}, "", "", "{}", "tester"); err == nil {
		t.Fatal("空 scope_type 应返回错误")
	}
	if _, err := ConfigVersionRecord(&App{}, strings.Repeat("x", 33), "", "{}", "tester"); err == nil || !strings.Contains(err.Error(), "超长") {
		t.Fatalf("超长 scope_type 应在连库前校验报错，实际 err=%v", err)
	}
}
