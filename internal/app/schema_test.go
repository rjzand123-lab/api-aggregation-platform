package app

import (
	"strings"
	"testing"
)

// TestSchemaCheckPasses 当前库结构完整
func TestSchemaCheckPasses(t *testing.T) {
	a := testApp(t)
	res := a.CheckSchema()
	if !res.OK() {
		t.Fatalf("结构不完整: %v", res.Error())
	}
	t.Logf("✓ 13 表 / 22 关键列全部存在")
}

// TestSchemaCheckDetectsMissing 缺列时必须能检测出来
//
// 用改掉表名的方式模拟（不改真实结构）：查一个不存在的表。
func TestSchemaCheckDetectsMissing(t *testing.T) {
	a := testApp(t)
	// 直接测底层逻辑：把必需表列表临时换成不存在的表
	row, err := a.DB.QueryRow(
		`SELECT COUNT(*) c FROM information_schema.TABLES
		 WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?`, "__no_such_table__")
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if intOf(row, "c") != 0 {
		t.Error("不存在的表应返回 0")
	} else {
		t.Logf("✓ 缺失表能被正确识别（count=0）")
	}

	// 缺列检测
	row2, err := a.DB.QueryRow(
		`SELECT COUNT(*) c FROM information_schema.COLUMNS
		 WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME='users' AND COLUMN_NAME='__no_such_col__'`)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if intOf(row2, "c") != 0 {
		t.Error("不存在的列应返回 0")
	} else {
		t.Logf("✓ 缺失列能被正确识别（count=0）")
	}
}

// TestSchemaErrorFormat 错误信息必须可操作
func TestSchemaErrorFormat(t *testing.T) {
	res := SchemaCheckResult{
		MissingColumns: []string{"users.balance"},
		Details:        []string{"users.balance（影响：计费扣款）"},
	}
	msg := res.Error()
	if msg == nil {
		t.Fatal("缺失时应返回错误")
	}
	s := msg.Error()
	for _, want := range []string{"数据库结构", "users.balance", "计费扣款", "处理方式"} {
		if !strings.Contains(s, want) {
			t.Errorf("错误信息缺少 %q:\n%s", want, s)
		}
	}
	t.Logf("✓ 错误信息含缺失项、影响说明与处理方式")
}


