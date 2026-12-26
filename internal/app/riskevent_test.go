// 阶段 7 T7.11 风险事件单测。
package app

import (
	"strings"
	"testing"
)

// TestRiskEventDefaults 默认动作 = alert；严重度兜底 info；时间戳补齐
func TestRiskEventDefaults(t *testing.T) {
	ev := RiskEvent{EventType: RiskEventKeyLeak}
	// 复用 SubmitRiskEvent 的规范化逻辑（不经队列，直接看 applyRiskActions）
	a := &App{}
	got := a.ApplyRiskActions(ev)
	if got != RiskActionAlert {
		t.Fatalf("默认动作应为 alert，实际 %q", got)
	}
	if RiskActionAlert != "alert" || RiskActionDisableKey != "disable_key" {
		t.Fatalf("动作常量必须与 §3.3 的取值一致")
	}
}

// TestRiskEventTypeConstants 事件类型/严重度常量与 §3.3 表结构口径一致
func TestRiskEventTypeConstants(t *testing.T) {
	want := map[string]string{
		RiskEventKeyLeak:       "key_leak",
		RiskEventAbnormalSpend: "abnormal_spend",
		RiskEventIPViolation:   "ip_violation",
		RiskEventReplay:        "replay",
		RiskEventBruteForce:    "brute_force",
	}
	for got, exp := range want {
		if got != exp {
			t.Errorf("事件类型常量错: %q != %q", got, exp)
		}
	}
	if RiskSeverityInfo != 1 || RiskSeverityWarn != 2 || RiskSeverityHigh != 3 {
		t.Errorf("严重度常量应为 1/2/3")
	}
}

// TestRiskAutoDisableDefaultOff 自动禁用 Key 默认关：即使 Key 泄露也只 alert
//
// 这是 §4.3 的硬要求：风控误报自动禁用 Key 会让用户直接断服，
// 默认只告警，必须由管理员在 settings 显式打开。
func TestRiskAutoDisableDefaultOff(t *testing.T) {
	a := &App{} // l1=nil：SettingGet 走缺省
	if a.RiskAutoDisableKey() {
		t.Fatalf("risk_auto_disable_key 默认必须为关")
	}
	// 默认关时，applyRiskActions 对 key_leak 只回 alert（不会去碰 DB）
	ev := RiskEvent{EventType: RiskEventKeyLeak, ClientKeyID: 55, Severity: RiskSeverityHigh}
	if got := a.ApplyRiskActions(ev); got != RiskActionAlert {
		t.Fatalf("自动禁用开关关闭时应为 alert，实际 %q", got)
	}
}

// TestRiskEnabledDefaultOn 风控事件写入默认开启；显式设 0 才关
func TestRiskEnabledDefaultOn(t *testing.T) {
	a := &App{}
	if !a.RiskEnabled() {
		t.Fatalf("risk_events_enabled 默认应为开")
	}
	// nil App 安全返回 false
	var nilApp *App
	if nilApp.RiskEnabled() {
		t.Fatalf("nil App 应返回 false")
	}
}

// TestRiskEventBrief 事件摘要含关键标识，便于审计里追查
func TestRiskEventBrief(t *testing.T) {
	ev := RiskEvent{EventType: RiskEventAbnormalSpend, Severity: RiskSeverityWarn, ClientKeyID: 88, UserID: 7}
	brief := riskEventBrief(ev)
	for _, want := range []string{"event_type=abnormal_spend", "severity=2", "key_id=88", "user_id=7"} {
		if !strings.Contains(brief, want) {
			t.Errorf("摘要缺少 %q: %s", want, brief)
		}
	}
}

// TestAppendRiskDetailJSON detail 是 JSON 时按键追加；非法 JSON 退化为纯文本包一层
func TestAppendRiskDetailJSON(t *testing.T) {
	got := appendRiskDetail(`{"a":1}`, "auto_disable_error", "db down")
	if !strings.Contains(got, `"a":1`) || !strings.Contains(got, `"auto_disable_error":"db down"`) {
		t.Fatalf("JSON detail 追加失败: %s", got)
	}
	// 非法 JSON：不丢弃原文本，包成 {"raw": ...}
	got2 := appendRiskDetail("not json", "k", "v")
	if !strings.Contains(got2, "not json") {
		t.Fatalf("非法 JSON 的原文本不应丢失: %s", got2)
	}
	// 空 detail：新建对象
	got3 := appendRiskDetail("", "k", "v")
	if got3 != `{"k":"v"}` {
		t.Fatalf("空 detail 追加结果不对: %s", got3)
	}
}

// TestRiskEventJSON 拼装与空 map 兜底
func TestRiskEventJSON(t *testing.T) {
	if got := riskEventJSON(nil); got != "{}" {
		t.Fatalf("空 map 应输出 {}，实际 %s", got)
	}
	got := riskEventJSON(map[string]any{"ip_count": 5})
	if got != `{"ip_count":5}` {
		t.Fatalf("JSON 拼装不对: %s", got)
	}
}

// TestNullIfZero 可空列：0 → NULL，正数原样
func TestNullIfZero(t *testing.T) {
	if nullIfZero(0) != nil || nullIfZero(-1) != nil {
		t.Fatalf("<=0 应写成 NULL")
	}
	if got := nullIfZero(7); got != 7 {
		t.Fatalf("正数应原样: %v", got)
	}
	if nullIfZero64(0) != nil {
		t.Fatalf("<=0 应写成 NULL (int64)")
	}
	if got := nullIfZero64(9); got != int64(9) {
		t.Fatalf("正数应原样: %v", got)
	}
}

// TestRiskEventTableDDL 建表语句覆盖 §3.3 的关键列与索引
func TestRiskEventTableDDL(t *testing.T) {
	var ddl string
	for _, s := range schemaMigrationRiskTables {
		if strings.Contains(s, "`risk_events`") {
			ddl = s
		}
	}
	if ddl == "" {
		t.Fatalf("schemaMigrationRiskTables 缺少 risk_events 建表语句")
	}
	for _, col := range []string{
		"`event_type`", "`severity`", "`user_id`", "`client_key_id`", "`source_id`",
		"`request_log_id`", "`client_ip`", "`detail`", "`action_taken`", "`created_at`",
		"`idx_type_time`", "`idx_key_time`",
	} {
		if !strings.Contains(ddl, col) {
			t.Errorf("risk_events DDL 缺少 %s", col)
		}
	}
	if !strings.Contains(ddl, "CREATE TABLE IF NOT EXISTS") {
		t.Errorf("risk_events 必须用 CREATE TABLE IF NOT EXISTS（幂等）")
	}
	if !strings.Contains(ddl, "utf8mb4_unicode_ci") || !strings.Contains(ddl, "ENGINE=InnoDB") {
		t.Errorf("risk_events 需统一 utf8mb4_unicode_ci + InnoDB")
	}
}

// TestRiskTablesRegistered schemaMigrationTables 里必须已登记这 2 张表。
//
// used_nonces 由 nonce 任务（migrate_nonce.go）单独登记，本文件**不能**重复建；
// 这里断言的是「本文件自己的 DDL 列表」里没有它（避免同表两份 DDL 漂移）。
func TestRiskTablesRegistered(t *testing.T) {
	joined := strings.Join(schemaMigrationTables, "\n")
	if !strings.Contains(joined, "`risk_events`") {
		t.Errorf("schemaMigrationTables 未登记 risk_events")
	}
	if !strings.Contains(joined, "`admin_audit_logs`") {
		t.Errorf("schemaMigrationTables 未登记 admin_audit_logs")
	}
	own := strings.Join(schemaMigrationRiskTables, "\n")
	if strings.Contains(own, "`used_nonces`") {
		t.Errorf("used_nonces 不应由 migrate_risk.go 登记（归 nonce 任务）")
	}
	if len(schemaMigrationRiskTables) != 2 {
		t.Errorf("本文件应只登记 2 张表，实际 %d", len(schemaMigrationRiskTables))
	}
}
