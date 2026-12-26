// 阶段 8 迁移静态测试：只断言清单与 DDL 结构，不执行任何 DDL/DML。
package app

import (
	"strings"
	"testing"
)

// TestMigrateObservabilityTablesDDL 6 张新表 DDL 含关键列与唯一键，hourly/daily 用 hour/day 列。
func TestMigrateObservabilityTablesDDL(t *testing.T) {
	want := map[string][]string{
		"metrics_minute":    {"`minute`", "`model`", "`source_id`", "`source_key_id`", "`user_id`", "`protocol`", "`latency_sum_ms`", "`ttft_sum_ms`", "`ttft_count`", "`cost`", "`max_concurrency`", "`avg_concurrency`", "`histogram`", "uk_dim_minute", "idx_minute"},
		"metrics_hourly":    {"`hour`", "uk_dim_hour", "idx_hour"},
		"metrics_daily":     {"`day`", "uk_dim_day", "idx_day"},
		"alert_rules":       {"`name`", "`metric`", "`dimension`", "`operator`", "`threshold`", "`window_sec`", "`for_sec`", "`severity`", "`enabled`", "`cooldown_sec`", "idx_enabled"},
		"alerts":            {"`rule_id`", "`fingerprint`", "`status`", "`severity`", "`value`", "`threshold`", "`summary`", "`detail`", "`sample_request_id`", "`fired_at`", "`acked_by`", "`acked_at`", "`resolved_at`", "idx_status_time", "idx_fingerprint"},
		"log_archive_index": {"`archive_type`", "`period_start`", "`period_end`", "`path`", "`rows`", "`bytes`", "`checksum`", "`status`", "idx_type_period"},
	}
	seen := map[string]bool{}
	for _, ddl := range schemaMigrationObservabilityTables {
		if !strings.HasPrefix(ddl, "CREATE TABLE IF NOT EXISTS `") {
			t.Fatalf("建表语句必须以 CREATE TABLE IF NOT EXISTS 开头: %.40s", ddl)
		}
		if strings.Contains(strings.ToUpper(ddl), " LIKE ") {
			t.Fatalf("不允许使用 CREATE TABLE ... LIKE: %s", tableNameOfCreate(ddl))
		}
		name := tableNameOfCreate(ddl)
		cols, ok := want[name]
		if !ok {
			t.Fatalf("出现未预期的表 %q", name)
		}
		for _, c := range cols {
			if !strings.Contains(ddl, c) {
				t.Errorf("表 %s 的 DDL 缺少 %s", name, c)
			}
		}
		if !strings.Contains(ddl, "utf8mb4") || !strings.Contains(ddl, "ENGINE=InnoDB") {
			t.Errorf("表 %s 未统一 utf8mb4 / InnoDB", name)
		}
		seen[name] = true
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("缺少新表 DDL: %s", name)
		}
	}
	if len(schemaMigrationObservabilityTables) != 6 {
		t.Errorf("阶段 8 新表应为 6 张，实际 %d", len(schemaMigrationObservabilityTables))
	}
}

// TestMigrateObservabilityColsAndIndexes request_logs 6 个补列 + 2 个索引已登记，且不重复登记 request_id。
func TestMigrateObservabilityColsAndIndexes(t *testing.T) {
	wantCols := map[string]string{
		"protocol":             "varchar(16)",
		"upstream_model":       "varchar(100)",
		"upstream_status":      "int(11) NOT NULL DEFAULT '0'",
		"retry_count":          "int(11) NOT NULL DEFAULT '0'",
		"error_reason":         "varchar(64)",
		"concurrency_at_start": "int(11) NOT NULL DEFAULT '0'",
	}
	got := map[string]bool{}
	for _, c := range schemaMigrationsObservabilityCols {
		if c.Table != "request_logs" || c.Column == "" || strings.TrimSpace(c.DDL) == "" || strings.TrimSpace(c.Why) == "" {
			t.Errorf("补列条目不完整: %+v", c)
			continue
		}
		if c.Column == "request_id" {
			t.Error("不应重复登记 request_id（已在 migrate_governance.go）")
		}
		if ddl, ok := wantCols[c.Column]; ok && !strings.Contains(c.DDL, ddl) {
			t.Errorf("request_logs.%s DDL 不符合约定: %s", c.Column, c.DDL)
		}
		got[c.Column] = true
	}
	for col := range wantCols {
		if !got[col] {
			t.Errorf("补列清单缺少 request_logs.%s", col)
		}
	}
	wantIdx := map[string]string{
		"idx_model_time":  "(`model`, `created_at`)",
		"idx_source_time": "(`source_id`, `created_at`)",
	}
	seenIdx := map[string]bool{}
	for _, idx := range schemaIndexesObservability {
		if idx.Table != "request_logs" {
			t.Errorf("索引表应为 request_logs，实际 %s", idx.Table)
		}
		if want, ok := wantIdx[idx.Name]; ok && !strings.Contains(idx.SQL, want) {
			t.Errorf("索引 %s SQL 不符: %s", idx.Name, idx.SQL)
		}
		seenIdx[idx.Name] = true
	}
	for name := range wantIdx {
		if !seenIdx[name] {
			t.Errorf("索引清单缺少 %s", name)
		}
	}
}

// TestMigrateObservabilityRegistered 表/列/索引均已追加到全局清单，版本已 bump。
func TestMigrateObservabilityRegistered(t *testing.T) {
	tables := map[string]bool{}
	for _, sql := range schemaMigrationTables {
		tables[tableNameOfCreate(sql)] = true
	}
	for _, name := range []string{"metrics_minute", "metrics_hourly", "metrics_daily", "alert_rules", "alerts", "log_archive_index"} {
		if !tables[name] {
			t.Errorf("schemaMigrationTables 缺少 %s", name)
		}
	}
	cols := map[string]bool{}
	for _, c := range schemaMigrationsCore {
		cols[c.Table+"."+c.Column] = true
	}
	for _, col := range []string{"protocol", "upstream_model", "upstream_status", "retry_count", "error_reason", "concurrency_at_start"} {
		if !cols["request_logs."+col] {
			t.Errorf("schemaMigrationsCore 缺少 request_logs.%s", col)
		}
	}
	idx := map[string]bool{}
	for _, i := range schemaMigrationIndexes {
		idx[i.Table+"."+i.Name] = true
	}
	for _, name := range []string{"idx_model_time", "idx_source_time"} {
		if !idx["request_logs."+name] {
			t.Errorf("schemaMigrationIndexes 缺少 request_logs.%s", name)
		}
	}
	if currentSchemaVersion < 2026122602 {
		t.Errorf("currentSchemaVersion 应不低于 2026122602，实际 %d", currentSchemaVersion)
	}
}
