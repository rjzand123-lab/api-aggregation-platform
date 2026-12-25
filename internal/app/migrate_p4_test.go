// 阶段 4 迁移的纯静态性质测试（不执行任何 DDL/DML）。
//
// 覆盖：4 表 DDL 结构、8 个补列、索引清单、回滚脚本内容。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMigrateP4TablesDDL 校验 4 张新表的建表语句包含预期表名、关键列与字符集
func TestMigrateP4TablesDDL(t *testing.T) {
	want := map[string][]string{
		"circuit_breaker_state": {"`scope`", "`target_id`", "`state`", "`fail_count`", "`success_count`", "`consecutive_fail`", "`last_error_code`", "`opened_at`", "`open_until`", "`half_open_probes`", "`manual_override`", "`uk_scope_target`", "`idx_state`"},
		"dispatch_decisions":    {"`request_id`", "`client_key_id`", "`public_model`", "`strategy`", "`candidates_json`", "`excluded_json`", "`chosen_channel_id`", "`chosen_account_id`", "`chosen_upstream_model`", "`capability_snapshot_id`", "`reason`", "`session_id`", "`idx_request`", "`idx_created`", "`idx_channel`"},
		"session_bindings":      {"`session_id`", "`client_key_id`", "`user_id`", "`channel_id`", "`provider_id`", "`account_id`", "`account_key`", "`upstream_model`", "`public_model`", "`capability_snapshot_id`", "`last_used_at`", "`expires_at`", "`bind_generation`", "`invalidated_reason`", "`is_active`", "`idx_session`", "`idx_key`"},
		"health_checks":         {"`scope`", "`target_id`", "`check_type`", "`ok`", "`latency_ms`", "`status_code`", "`error_message`", "`checked_at`", "`idx_target`"},
	}
	seen := map[string]bool{}
	for _, ddl := range schemaMigrationP4Tables {
		if strings.TrimSpace(ddl) == "" {
			t.Fatalf("schemaMigrationP4Tables 存在空 DDL")
		}
		if !strings.HasPrefix(ddl, "CREATE TABLE IF NOT EXISTS `") {
			t.Fatalf("建表语句必须以 CREATE TABLE IF NOT EXISTS 开头: %.40s", ddl)
		}
		name := tableNameOfCreate(ddl)
		cols, ok := want[name]
		if !ok {
			t.Fatalf("出现未预期的表 %q", name)
		}
		for _, c := range cols {
			if !strings.Contains(ddl, c) {
				t.Errorf("表 %s 的 DDL 缺少关键列/索引 %s", name, c)
			}
		}
		if !strings.Contains(ddl, "utf8mb4") || !strings.Contains(ddl, "COLLATE=utf8mb4_unicode_ci") {
			t.Errorf("表 %s 未统一 utf8mb4_unicode_ci", name)
		}
		if !strings.Contains(ddl, "ENGINE=InnoDB") {
			t.Errorf("表 %s 未指定 ENGINE=InnoDB", name)
		}
		seen[name] = true
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("缺少新表 DDL: %s", name)
		}
	}
	if len(schemaMigrationP4Tables) != 4 {
		t.Errorf("阶段 4 新表应为 4 张，实际 %d", len(schemaMigrationP4Tables))
	}
}

// TestMigrateP4ColsAndIndexes 校验补列清单完整（request_logs 3 / source_keys 3 / api_sources 2）与索引清单
func TestMigrateP4ColsAndIndexes(t *testing.T) {
	want := map[string][]string{
		"request_logs": {"dispatch_decision_id", "session_id", "dispatch_strategy"},
		"source_keys":  {"cooldown_until", "cooldown_reason", "cooldown_hits"},
		"api_sources":  {"consecutive_fail", "cooldown_hits"},
	}
	got := map[string]map[string]bool{}
	total := 0
	for _, c := range schemaMigrationsP4Core {
		if c.Table == "" || c.Column == "" || strings.TrimSpace(c.DDL) == "" || strings.TrimSpace(c.Why) == "" {
			t.Errorf("补列条目字段不完整: %+v", c)
			continue
		}
		if got[c.Table] == nil {
			got[c.Table] = map[string]bool{}
		}
		got[c.Table][c.Column] = true
		total++
	}
	wantTotal := 0
	for tbl, cols := range want {
		for _, col := range cols {
			wantTotal++
			if !got[tbl][col] {
				t.Errorf("补列清单缺少 %s.%s", tbl, col)
			}
		}
	}
	if wantTotal != 8 {
		t.Fatalf("测试期望补列应为 8 列，实际 %d", wantTotal)
	}
	if total != wantTotal {
		t.Errorf("阶段 4 补列应为 %d 条，实际 %d", wantTotal, total)
	}

	seenIdx := map[string]bool{}
	for _, idx := range schemaIndexesP4 {
		if idx.Table == "" || idx.Name == "" || !strings.HasPrefix(idx.SQL, "CREATE INDEX ") || !strings.Contains(idx.SQL, idx.Name) {
			t.Errorf("索引 %s.%s 的 SQL 非法: %s", idx.Table, idx.Name, idx.SQL)
		}
		if strings.TrimSpace(idx.Why) == "" {
			t.Errorf("索引 %s.%s 缺少 Why 说明", idx.Table, idx.Name)
		}
		seenIdx[idx.Table+"."+idx.Name] = true
	}
	if len(schemaIndexesP4) == 0 {
		t.Errorf("阶段 4 索引清单不应为空")
	}
	if !seenIdx["request_logs.idx_session_id"] {
		t.Errorf("索引清单缺少 request_logs.idx_session_id")
	}
}

// TestMigrateP4RollbackSQL 校验回滚脚本存在且包含 4 个 DROP TABLE 与 8 个列名
func TestMigrateP4RollbackSQL(t *testing.T) {
	p := filepath.Join("..", "..", "scripts", "rollback-p4.sql")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("读取回滚脚本失败: %v", err)
	}
	sql := string(b)
	for _, tbl := range []string{"circuit_breaker_state", "dispatch_decisions", "session_bindings", "health_checks"} {
		if !strings.Contains(sql, "DROP TABLE IF EXISTS `"+tbl+"`") {
			t.Errorf("回滚脚本缺少 DROP TABLE %s", tbl)
		}
	}
	for _, col := range []string{"dispatch_decision_id", "session_id", "dispatch_strategy", "cooldown_until", "cooldown_reason", "cooldown_hits", "consecutive_fail"} {
		if !strings.Contains(sql, "DROP COLUMN `"+col+"`") {
			t.Errorf("回滚脚本缺少 DROP COLUMN %s", col)
		}
	}
	if !strings.Contains(sql, "备份") {
		t.Errorf("回滚脚本缺少备份提示")
	}
}

// TestMigrateP4SchemaGen 校验 schema_gen.go 新表 DDL 与补列已同步
func TestMigrateP4SchemaGen(t *testing.T) {
	p := filepath.Join("..", "install", "schema_gen.go")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("读取 schema_gen.go 失败: %v", err)
	}
	s := string(b)
	for _, tbl := range []string{"circuit_breaker_state", "dispatch_decisions", "session_bindings", "health_checks"} {
		if !strings.Contains(s, "{\""+tbl+"\", \"CREATE TABLE IF NOT EXISTS `"+tbl+"`") {
			t.Errorf("schema_gen.go 缺少新表 %s 的 DDL 条目", tbl)
		}
	}
	for _, col := range []string{"dispatch_decision_id", "session_id", "dispatch_strategy", "cooldown_until", "cooldown_reason", "cooldown_hits", "consecutive_fail"} {
		if !strings.Contains(s, "`"+col+"`") {
			t.Errorf("schema_gen.go 缺少新列 %s", col)
		}
	}
}
