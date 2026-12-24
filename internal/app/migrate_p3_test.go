// 阶段 3 迁移的纯静态性质与幂等性测试（不执行任何 DDL/DML）。
//
// 覆盖：7 表 DDL 结构、18 个补列、3 个索引、回填函数空库安全返回。
// 需要连库的只读校验在连不上时 t.Skip。详细决策记录已移入知识库与提交说明。
package app

import (
	"strings"
	"testing"

	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
)

// TestMigrateP3TablesDDL 校验 7 张新表的建表语句包含预期表名、关键列与字符集
func TestMigrateP3TablesDDL(t *testing.T) {
	want := map[string][]string{
		"providers":                  {"`id`", "`code`", "`name`", "`kind`", "`website`", "`status`", "`remark`", "`created_at`", "`updated_at`", "`uk_code`"},
		"model_definitions":          {"`model_key`", "`scope`", "`capabilities`", "`params`", "`source`", "`uk_scope_key`"},
		"model_versions":             {"`model_key`", "`scope`", "`version`", "`status`", "`capabilities_def_id`", "`effective_from`", "`uk_key_version`"},
		"upstream_models":            {"`provider_id`", "`upstream_name`", "`channel_id`", "`display_name`", "`status`", "`uk_provider_channel_name`"},
		"model_alias_bindings":       {"`public_model`", "`provider_id`", "`channel_id`", "`upstream_model`", "`upstream_model_id`", "`priority`", "`status`", "`migrated_from`", "`uk_binding`"},
		"model_capability_snapshots": {"`provider_id`", "`channel_id`", "`upstream_model`", "`version`", "`capabilities`", "`capability_hash`", "`captured_from`"},
		"model_price_versions":       {"`model_key`", "`scope`", "`price_rule_id`", "`version`", "`effective_from`", "`effective_to`"},
	}
	seen := map[string]bool{}
	for _, ddl := range schemaMigrationP3Tables {
		if strings.TrimSpace(ddl) == "" {
			t.Fatalf("schemaMigrationP3Tables 存在空 DDL")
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
	if len(schemaMigrationP3Tables) != 7 {
		t.Errorf("阶段 3 新表应为 7 张，实际 %d", len(schemaMigrationP3Tables))
	}
}

// TestMigrateP3ColsAndIndexes 校验补列清单完整（api_sources 7 / source_keys 9 / request_logs 2）与 3 个索引
func TestMigrateP3ColsAndIndexes(t *testing.T) {
	want := map[string][]string{
		"api_sources":  {"provider_id", "weight", "connect_timeout_ms", "max_conns", "status_reason", "disabled_at", "model_map_capability"},
		"source_keys":  {"account_key", "weight", "max_concurrency", "rpm_limit", "tpm_limit", "expires_at", "status_reason", "last_error_at", "last_error_code"},
		"request_logs": {"capability_snapshot_id", "upstream_model_version"},
	}
	got := map[string]map[string]bool{}
	for _, c := range schemaMigrationsP3Core {
		if c.Table == "" || c.Column == "" || strings.TrimSpace(c.DDL) == "" || strings.TrimSpace(c.Why) == "" {
			t.Errorf("补列条目字段不完整: %+v", c)
			continue
		}
		if got[c.Table] == nil {
			got[c.Table] = map[string]bool{}
		}
		got[c.Table][c.Column] = true
	}
	total := 0
	for tbl, cols := range want {
		for _, col := range cols {
			total++
			if !got[tbl][col] {
				t.Errorf("补列清单缺少 %s.%s", tbl, col)
			}
		}
	}
	if len(schemaMigrationsP3Core) != total {
		t.Errorf("阶段 3 补列应为 %d 条，实际 %d", total, len(schemaMigrationsP3Core))
	}

	wantIdx := map[string]string{
		"api_sources.idx_provider":       "api_sources",
		"source_keys.idx_source_account": "source_keys",
		"source_keys.idx_expires":        "source_keys",
	}
	seenIdx := map[string]bool{}
	for _, idx := range schemaIndexesP3 {
		key := idx.Table + "." + idx.Name
		if _, ok := wantIdx[key]; !ok {
			t.Errorf("出现未预期索引 %s", key)
			continue
		}
		if !strings.HasPrefix(idx.SQL, "CREATE INDEX ") || !strings.Contains(idx.SQL, idx.Name) {
			t.Errorf("索引 %s 的 SQL 非法: %s", key, idx.SQL)
		}
		if strings.TrimSpace(idx.Why) == "" {
			t.Errorf("索引 %s 缺少 Why 说明", key)
		}
		seenIdx[key] = true
	}
	for key := range wantIdx {
		if !seenIdx[key] {
			t.Errorf("索引清单缺少 %s", key)
		}
	}
}

// TestMigrateP3BackfillNilDBSafe 回填入口在 a.DB==nil（以及 nil App）时安全返回不 panic
func TestMigrateP3BackfillNilDBSafe(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("空库回填发生 panic: %v", r)
		}
	}()
	(&App{}).MigrateP3Backfill()
	var nilApp *App
	nilApp.MigrateP3Backfill()
}

// TestP3BindingsOfSourceFlatten 纯函数展平口径：upstream 一律存源内身份 SourceModelID
//
// model_map 只由解析器应用，迁移不做映射（§5.2）；三类来源各展开为绑定行。
func TestP3BindingsOfSourceFlatten(t *testing.T) {
	src := map[string]any{
		"models":        `["m1","*","m2","m2"]`,
		"model_map":     `{"alias2":"up2","m2":"upm2"}`,
		"model_aliases": `{"m1":"pub1"}`,
	}
	got := p3BindingsOfSource(src)
	type key struct{ pub, up, from string }
	seen := map[key]bool{}
	for _, b := range got {
		seen[key{b.publicModel, b.upstreamModel, b.migratedFrom}] = true
	}
	// models 真名：upstream 用源内原名，不过 model_map（m2 不变成 upm2）
	if !seen[key{"m1", "m1", "source_models"}] {
		t.Errorf("缺少 source_models 绑定 m1→m1")
	}
	if !seen[key{"m2", "m2", "source_models"}] {
		t.Errorf("缺少 source_models 绑定 m2→m2（upstream 应为源内原名）")
	}
	if seen[key{"m2", "upm2", "source_models"}] {
		t.Errorf("models 真名不应经 model_map 映射上游名")
	}
	// aliases：public=对外别名，upstream=源内模型
	if !seen[key{"pub1", "m1", "source_aliases"}] {
		t.Errorf("缺少 source_aliases 绑定 pub1→m1")
	}
	// model_map：保留源内身份 k 作 upstream，解析器再应用映射得到 v
	if !seen[key{"alias2", "alias2", "source_model_map"}] {
		t.Errorf("缺少 source_model_map 绑定 alias2→alias2")
	}
	if seen[key{"alias2", "up2", "source_model_map"}] {
		t.Errorf("model_map 绑定不应把映射值 up2 写进 upstream_model")
	}
	// m2 同时出现在 models 与 model_map 键：与 INSERT IGNORE 同口径，source_models 先占位
	if seen[key{"m2", "m2", "source_model_map"}] {
		t.Errorf("m2 已由 source_models 绑定，不应再展开 source_model_map")
	}
	// "*" 通配符不作为绑定
	for _, b := range got {
		if b.publicModel == "*" || b.upstreamModel == "*" {
			t.Errorf("通配符不应展开为绑定: %+v", b)
		}
	}
	// 重复输入不产生重复行；重复调用结果稳定
	if len(got) != 4 {
		t.Errorf("展平结果应为 4 条（m1/m2/pub1/alias2），实际 %d: %+v", len(got), got)
	}
	if len(p3BindingsOfSource(src)) != len(got) {
		t.Errorf("展平结果不稳定")
	}
}

// TestMigrateP3SchemaReadOnly 只读校验已迁移库的结构（连不上库则跳过，不执行 DDL/DML）
func TestMigrateP3SchemaReadOnly(t *testing.T) {
	cfg, err := config.Load("../..")
	if err != nil {
		t.Skipf("读不到配置，跳过：%v", err)
	}
	pool := mydb.Open(mydb.Config{
		Host: cfg.DB.Host, Port: cfg.DB.Port,
		User: cfg.DB.User, Pass: cfg.DB.Pass, DBName: cfg.DB.Name,
		Timeout: 3, PoolSize: 2,
	})
	if _, err := pool.Query("SELECT 1"); err != nil {
		t.Skipf("连不上 MySQL，跳过：%v", err)
	}
	a := &App{DB: pool}
	for _, ddl := range schemaMigrationP3Tables {
		name := tableNameOfCreate(ddl)
		if !a.tableExists(name) {
			t.Skipf("测试库尚未迁移（缺表 %s），跳过只读校验", name)
		}
	}
	for _, c := range schemaMigrationsP3Core {
		if !a.columnExists(c.Table, c.Column) {
			t.Errorf("迁移后仍缺列 %s.%s", c.Table, c.Column)
		}
	}
	for _, idx := range schemaIndexesP3 {
		if !a.indexExists(idx.Table, idx.Name) {
			t.Errorf("迁移后仍缺索引 %s.%s", idx.Table, idx.Name)
		}
	}
}
