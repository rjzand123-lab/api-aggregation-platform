// 阶段 7 T7.12 管理操作审计单测。
package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAuditDetailCleanJSON 白名单过滤 + 敏感字段遮蔽
func TestAuditDetailCleanJSON(t *testing.T) {
	raw := `{"user_id":12,"enabled":1,"password":"hunter2","api_key":"a1b2c3d4e5f6a7b8c9d0","request_body":"{\"messages\":[...]}"}`
	got := auditDetailClean(raw)
	// 白名单字段保留
	if !strings.Contains(got, `"user_id":12`) || !strings.Contains(got, `"enabled":1`) {
		t.Errorf("白名单字段应保留: %s", got)
	}
	// 敏感字段整字段遮蔽
	if !strings.Contains(got, `"password":"***"`) {
		t.Errorf("password 应被遮蔽: %s", got)
	}
	if !strings.Contains(got, `"api_key":"***"`) {
		t.Errorf("api_key 应被遮蔽: %s", got)
	}
	// 白名单外字段整字段丢弃（request_body 不落审计）
	if strings.Contains(got, "request_body") || strings.Contains(got, "hunter2") {
		t.Errorf("请求体与敏感值不应出现在审计 detail: %s", got)
	}
}

// TestAuditDetailCleanPlainText 非 JSON 的普通摘要：保留文本但遮蔽长密钥形态
func TestAuditDetailCleanPlainText(t *testing.T) {
	raw := "禁用用户 uid=12 key=9f8e7d6c5b4a3f2e1d0c 已生效"
	got := auditDetailClean(raw)
	if strings.Contains(got, "9f8e7d6c5b4a3f2e1d0c") {
		t.Errorf("长密钥形态应被遮蔽: %s", got)
	}
	if !strings.Contains(got, "禁用用户 uid=12") {
		t.Errorf("普通文本应保留: %s", got)
	}
}

// TestMaskLongSecrets 长混合串遮蔽；短串/纯数字/纯字母不动
func TestMaskLongSecrets(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"aaa-9f8e7d6c5b4a3f2e1d0cX", "aaa-***"}, // >=16 位含字母数字 → 遮
		{"20260101123045", "20260101123045"},     // 纯数字不动
		{"abcdefghijklmnop", "abcdefghijklmnop"}, // 纯字母不动
		{"abc123", "abc123"},                     // 太短不动
		{"价格 12.50 元", "价格 12.50 元"},
	}
	for _, tc := range cases {
		got := maskLongSecrets(tc.in)
		if got != tc.want {
			t.Errorf("maskLongSecrets(%q)=%q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestAuditFieldSensitive 敏感字段名判定（大小写不敏感、含子串）
func TestAuditFieldSensitive(t *testing.T) {
	for _, k := range []string{"password", "user_password", "api_key", "apikey", "token", "authorization", "cookie", "secret", "csrf"} {
		if !auditFieldSensitive(k) {
			t.Errorf("字段 %q 应判为敏感", k)
		}
	}
	for _, k := range []string{"user_id", "enabled", "remark", "amount", "route"} {
		if auditFieldSensitive(k) {
			t.Errorf("字段 %q 不应判为敏感", k)
		}
	}
}

// TestAuditFieldAllowed 白名单判定
func TestAuditFieldAllowed(t *testing.T) {
	for _, k := range []string{"user_id", "key_id", "enabled", "amount", "remark", "route"} {
		if !auditFieldAllowed(k) {
			t.Errorf("字段 %q 应在白名单", k)
		}
	}
	for _, k := range []string{"password", "request_body", "messages", "unknown_field"} {
		if auditFieldAllowed(k) {
			t.Errorf("字段 %q 不应在白名单", k)
		}
	}
}

// TestTruncateRunes 按 rune 截断：不切坏多字节字符
func TestTruncateRunes(t *testing.T) {
	if got := truncateRunes("中文测试", 2); got != "中文" {
		t.Errorf("按 rune 截断不对: %q", got)
	}
	if got := truncateRunes("abc", 10); got != "abc" {
		t.Errorf("未超长应原样: %q", got)
	}
	if got := truncateRunes("中文", 0); got != "中文" {
		t.Errorf("n<=0 应原样返回: %q", got)
	}
}

// TestAdminAuditTargetType 路由 → 目标类型归类（展示用）
func TestAdminAuditTargetType(t *testing.T) {
	cases := map[string]string{
		"user_toggle":       "user",
		"user_set_level":    "user",
		"key_toggle":        "client_key",
		"source_save":       "source",
		"model_bind":        "source",
		"settings_save":     "settings",
		"rpm_level_set":     "settings",
		"admin_role_save":   "admin",
		"product_save":      "product",
		"ticket_reply":      "ticket",
		"order_cancel":      "finance",
		"risk_event_detail": "risk_event",
		"unknown_route":     "unknown",
	}
	for route, want := range cases {
		if got := AdminAuditTargetType(route); got != want {
			t.Errorf("AdminAuditTargetType(%q)=%q, want %q", route, got, want)
		}
	}
}

// TestAdminAuditTableDDL 建表语句覆盖 §3.3 的列与索引
func TestAdminAuditTableDDL(t *testing.T) {
	var ddl string
	for _, s := range schemaMigrationRiskTables {
		if strings.Contains(s, "`admin_audit_logs`") {
			ddl = s
		}
	}
	if ddl == "" {
		t.Fatalf("缺少 admin_audit_logs 建表语句")
	}
	for _, col := range []string{
		"`admin_id`", "`admin_username`", "`route`", "`method`", "`target_type`",
		"`target_id`", "`result`", "`error_message`", "`client_ip`", "`user_agent`",
		"`request_id`", "`detail`", "`created_at`", "`idx_admin_time`", "`idx_route_time`",
	} {
		if !strings.Contains(ddl, col) {
			t.Errorf("admin_audit_logs DDL 缺少 %s", col)
		}
	}
	if !strings.Contains(ddl, "CREATE TABLE IF NOT EXISTS") {
		t.Errorf("admin_audit_logs 必须用 CREATE TABLE IF NOT EXISTS")
	}
}

// TestAdminAuditHasNoDelete 只增不删：adminaudit.go 不得出现 DELETE/UPDATE 该表
//
// 源码级检查守住「审计表不可被代码删除」这条约束（表结构上也没有
// updated_at / status 列，不存在改的入口）。若日后需要清理，必须是
// 独立的、带审计的管理端接口，不能在这里悄悄加。
func TestAdminAuditHasNoDelete(t *testing.T) {
	p := filepath.Join(".", "adminaudit.go")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("读取 adminaudit.go 失败: %v", err)
	}
	src := string(b)
	for _, banned := range []string{"DELETE FROM admin_audit_logs", "UPDATE admin_audit_logs"} {
		if strings.Contains(src, banned) {
			t.Errorf("adminaudit.go 不应包含 %q（只增不删）", banned)
		}
	}
	if !strings.Contains(src, "func (a *App) WriteAdminAudit") {
		t.Errorf("adminaudit.go 缺少 WriteAdminAudit 入口")
	}
}
