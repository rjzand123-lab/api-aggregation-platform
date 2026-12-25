// 阶段 5 迁移与原文保留的纯逻辑测试（不执行任何 DDL/DML）。
package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMigrateP5TablesDDL 校验 3 张新表建表语句包含预期表名、关键列、字符集
func TestMigrateP5TablesDDL(t *testing.T) {
	want := map[string][]string{
		"token_estimators":   {"`estimator_id`", "`kind`", "`params_json`", "`version`", "`status`", "`uk_est_version`", "`idx_kind_status`"},
		"model_capabilities": {"`source_id`", "`model_id`", "`max_input_tokens`", "`context_window`", "`max_output_tokens`", "`thinking_support`", "`thinking_can_disable`", "`thinking_protocol`", "`supported_efforts_json`", "`cap_version`", "`uk_source_model`"},
		"raw_requests":       {"`request_id`", "`body_json`", "`prompt_redacted`", "`expires_at`", "`uk_request_id`", "`idx_expires`"},
	}
	seen := map[string]bool{}
	for _, ddl := range schemaMigrationP5Tables {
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
	if len(schemaMigrationP5Tables) != 3 {
		t.Errorf("阶段 5 新表应为 3 张，实际 %d", len(schemaMigrationP5Tables))
	}
}

// TestMigrateP5Cols 校验 request_logs 7 个诊断补列完整
func TestMigrateP5Cols(t *testing.T) {
	want := []string{
		"est_prompt_tokens", "est_completion_tokens", "est_estimator_id",
		"thinking_spec_json", "thinking_downgrade", "context_trim_json", "context_budget_json",
	}
	got := map[string]bool{}
	for _, c := range schemaMigrationsP5Core {
		if c.Table != "request_logs" || c.Column == "" || strings.TrimSpace(c.DDL) == "" || strings.TrimSpace(c.Why) == "" {
			t.Errorf("补列条目不完整: %+v", c)
			continue
		}
		got[c.Column] = true
	}
	for _, col := range want {
		if !got[col] {
			t.Errorf("补列清单缺少 request_logs.%s", col)
		}
	}
	if len(schemaMigrationsP5Core) != len(want) {
		t.Errorf("阶段 5 补列应为 %d 条，实际 %d", len(want), len(schemaMigrationsP5Core))
	}
}

// TestMigrateP5SchemaGen 校验 schema_gen.go 已同步新表与新列
func TestMigrateP5SchemaGen(t *testing.T) {
	p := filepath.Join("..", "install", "schema_gen.go")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("读取 schema_gen.go 失败: %v", err)
	}
	s := string(b)
	for _, tbl := range []string{"token_estimators", "model_capabilities", "raw_requests"} {
		if !strings.Contains(s, "{\""+tbl+"\", \"CREATE TABLE IF NOT EXISTS `"+tbl+"`") {
			t.Errorf("schema_gen.go 缺少新表 %s 的 DDL 条目", tbl)
		}
	}
	for _, col := range []string{"est_prompt_tokens", "est_completion_tokens", "est_estimator_id", "thinking_spec_json", "thinking_downgrade", "context_trim_json", "context_budget_json"} {
		if !strings.Contains(s, "`"+col+"`") {
			t.Errorf("schema_gen.go 缺少新列 %s", col)
		}
	}
}

// TestMigrateP5BackfillNilDBSafe 回填入口在 DB 不可用（nil App / nil DB）时安全返回
func TestMigrateP5BackfillNilDBSafe(t *testing.T) {
	var nilApp *App
	nilApp.MigrateContextCenterBackfill()
	(&App{}).MigrateContextCenterBackfill()
	if p5BackfillMarkKey != "p5_backfill_v1" {
		t.Errorf("回填标记键不应改变: %s", p5BackfillMarkKey)
	}
}

// TestMigrateP5RollbackSQL 校验回滚脚本存在且包含列与表名
func TestMigrateP5RollbackSQL(t *testing.T) {
	p := filepath.Join("..", "..", "scripts", "rollback-p5.sql")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("读取回滚脚本失败: %v", err)
	}
	s := string(b)
	for _, want := range []string{"est_prompt_tokens", "context_budget_json", "token_estimators", "model_capabilities", "raw_requests", "备份"} {
		if !strings.Contains(s, want) {
			t.Errorf("回滚脚本缺少 %s", want)
		}
	}
}

// TestDeriveThinkingCapsFromEffortJSON 能力推导：档位并集/可关闭/不支持
func TestDeriveThinkingCapsFromEffortJSON(t *testing.T) {
	if _, _, _, efforts := deriveThinkingCapsFromEffortJSON(""); len(efforts) != 0 {
		t.Fatalf("空 effort_json 不应推导出档位: %v", efforts)
	}
	raw := `{"options":["light","high","extra_high"],"can_disable":true}`
	support, canDisable, _, efforts := deriveThinkingCapsFromEffortJSON(raw)
	if support != 1 || canDisable != 1 {
		t.Fatalf("推导错误 support=%v canDisable=%v", support, canDisable)
	}
	joined := strings.Join(efforts, ",")
	for _, want := range []string{"low", "high", "xhigh"} {
		if !strings.Contains(joined, want) {
			t.Errorf("档位缺少 %s: %v", want, efforts)
		}
	}
	if s, _, _, _ := deriveThinkingCapsFromEffortJSON(`{"thinking_unsupported":true}`); s != 0 {
		t.Errorf("不支持思考应推导 support=0，实际 %v", s)
	}
}
