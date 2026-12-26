// 阶段 4 管理端调度接口离线测试：路由登记、未授权拒绝、配置校验、脱敏与 DB 不可用降级。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aiapigo/internal/app"
)

func TestAdminP4RoutesRegistered(t *testing.T) {
	want := map[string]bool{ // route -> 期望 ro
		"dispatch_settings":         true,
		"dispatch_set":              false,
		"dispatch_circuit_status":   true,
		"dispatch_circuit_reset":    false,
		"dispatch_health_status":    true,
		"dispatch_audit_list":       true,
		"dispatch_session_bindings": true,
		"dispatch_logs":             true,
	}
	for route, ro := range want {
		e, ok := adminHandlers[route]
		if !ok {
			t.Fatalf("管理端路由 %s 未登记", route)
		}
		if e.h == nil {
			t.Fatalf("管理端路由 %s 没有处理器", route)
		}
		if e.pub {
			t.Fatalf("管理端业务路由 %s 不应登记为 pub", route)
		}
		if e.ro != ro {
			t.Fatalf("管理端路由 %s ro=%v，期望 %v", route, e.ro, ro)
		}
	}
}

func TestAdminP4RoutesRequireLogin(t *testing.T) {
	s := &Server{App: &app.App{}, sess: newSessionStore()}
	for route := range map[string]bool{
		"dispatch_settings": true, "dispatch_set": true, "dispatch_circuit_status": true,
		"dispatch_circuit_reset": true, "dispatch_health_status": true,
		"dispatch_audit_list": true, "dispatch_session_bindings": true, "dispatch_logs": true,
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/admin?route="+route, nil)
		_, uid := s.sess.create(9, "user", "user")
		req.AddCookie(&http.Cookie{Name: userCookieName, Value: uid})
		rec := httptest.NewRecorder()
		s.handleAdminAPI(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("管理端路由 %s 未登录应 401，实际 %d: %s", route, rec.Code, rec.Body.String())
		}
	}
}

func TestNormalizeDispatchSettingRejectsBadValues(t *testing.T) {
	bad := []struct {
		key string
		val any
	}{
		{"cb_fail_rate", "abc"},
		{"cb_fail_rate", float64(1.5)},
		{"cb_fail_rate", float64(-0.1)},
		{"cb_fail_rate", true},
		{"dispatch_engine", "fast"},
		{"dispatch_strategy", "random"},
		{"dispatch_weight_source", "only_cost"},
		{"dispatch_audit_sample", "150"},
		{"cb_min_requests", "0"},
		{"dispatch_circuit_enabled", "maybe"},
		{"dispatch_health_interval", "1"},
		{"not_registered_key", "1"},
	}
	for _, tc := range bad {
		if _, msg := normalizeDispatchSetting(tc.key, tc.val); msg == "" {
			t.Fatalf("非法值必须拒绝: key=%s val=%v", tc.key, tc.val)
		}
	}

	good := []struct {
		key  string
		val  any
		want string
	}{
		{"dispatch_engine", " Enabled ", "enabled"},
		{"dispatch_strategy", "round_robin", "round_robin"},
		{"dispatch_weight_source", "account", "account"},
		{"cb_fail_rate", float64(0.5), "0.5"},
		{"cb_fail_rate", "0.25", "0.25"},
		{"dispatch_circuit_enabled", true, "1"},
		{"dispatch_health_check_enabled", "off", "0"},
		{"dispatch_audit_sample", float64(50), "50"},
	}
	for _, tc := range good {
		got, msg := normalizeDispatchSetting(tc.key, tc.val)
		if msg != "" {
			t.Fatalf("合法值被拒: key=%s val=%v msg=%s", tc.key, tc.val, msg)
		}
		if got != tc.want {
			t.Fatalf("归一结果不对: key=%s got=%q want=%q", tc.key, got, tc.want)
		}
	}
}

func TestAdminDispatchRowsSanitized(t *testing.T) {
	rows := []map[string]any{{
		"id": 1, "session_id": "s1", "prompt_tokens": 12, "completion_tokens": 3,
		"api_key": "sk-secret-123", "key_value": "sk-plain-999", "authorization": "Bearer xyz",
		"access_token": "tok-abc", "token": "tok", "password": "p", "secret_key": "s",
		"account_key": "acct-1",
	}}
	out := sanitizeAdminDispatchRows(rows)
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, leak := range []string{"sk-secret-123", "sk-plain-999", "Bearer xyz", "tok-abc", "api_key", "key_value", "authorization", "secret_key"} {
		if strings.Contains(s, leak) {
			t.Fatalf("输出未脱敏，出现 %q：%s", leak, s)
		}
	}
	if !strings.Contains(s, `"prompt_tokens":12`) || !strings.Contains(s, `"account_key":"acct-1"`) {
		t.Fatalf("非敏感字段不应被剔除：%s", s)
	}
}

func TestRandomAssignScopeValidateAndNormalize(t *testing.T) {
	// 空对象 / 空串 / 空数组合法，归一为空数组（=不限）
	for _, raw := range []any{
		"",
		map[string]any{},
		map[string]any{"protocols": []any{}, "tiers": []any{}},
		`{"protocols":[],"tiers":[]}`,
	} {
		got, msg := normalizeDispatchSetting(randomAssignScopeKey, raw)
		if msg != "" {
			t.Fatalf("空配置应合法: raw=%v msg=%s", raw, msg)
		}
		if got != `{"protocols":[],"tiers":[]}` {
			t.Fatalf("空配置归一结果不对: raw=%v got=%s", raw, got)
		}
	}

	// 去空白、去重、合法档位
	got, msg := normalizeDispatchSetting(randomAssignScopeKey, map[string]any{
		"protocols": []any{" trae ", "trae", "kiro"},
		"tiers":     []any{"0", "3", "3", "4"},
	})
	if msg != "" {
		t.Fatalf("合法配置被拒: %s", msg)
	}
	want := `{"protocols":["trae","kiro"],"tiers":["0","3","4"]}`
	if got != want {
		t.Fatalf("归一结果不对: got=%s want=%s", got, want)
	}
	// JSON 字符串与对象两种形态结果一致
	gotStr, msgStr := normalizeDispatchSetting(randomAssignScopeKey, want)
	if msgStr != "" || gotStr != want {
		t.Fatalf("JSON 字符串形态结果不对: msg=%s got=%s", msgStr, gotStr)
	}

	// 非法值必须拒绝
	bad := []any{
		`not-json`,
		123,
		true,
		map[string]any{"protocols": "trae"},
		map[string]any{"protocols": []any{1}},
		map[string]any{"protocols": []any{"bad protocol"}},
		map[string]any{"tiers": "0"},
		map[string]any{"tiers": []any{"5"}},
		map[string]any{"tiers": []any{"free"}},
		map[string]any{"tiers": []any{0}},
	}
	for _, raw := range bad {
		if _, msg := normalizeDispatchSetting(randomAssignScopeKey, raw); msg == "" {
			t.Fatalf("非法值必须拒绝: %v", raw)
		}
	}
}

func TestRandomAssignScopeOfEmptyAndParsed(t *testing.T) {
	for _, raw := range []string{"", "  ", "not-json", "{}"} {
		obj := randomAssignScopeOf(raw)
		b, _ := json.Marshal(obj)
		if string(b) != `{"protocols":[],"tiers":[]}` {
			t.Fatalf("空/非法配置应返回空数组: raw=%q got=%s", raw, b)
		}
	}
	obj := randomAssignScopeOf(`{"protocols":["trae"],"tiers":["1"]}`)
	b, _ := json.Marshal(obj)
	if string(b) != `{"protocols":["trae"],"tiers":["1"]}` {
		t.Fatalf("解析结果不对: %s", b)
	}
}

func TestAdminDispatchDBUnavailableReturnsEmpty(t *testing.T) {
	if got := (&app.App{}).ListDispatchDecisions(map[string]any{}); len(got) != 0 {
		t.Fatalf("DB 不可用时调度决策应返回空: %v", got)
	}
	if got := (&app.App{}).ListSessionBindings(map[string]any{}); len(got) != 0 {
		t.Fatalf("DB 不可用时会话绑定应返回空: %v", got)
	}
	if got := (&app.App{}).SessionBindingHistory("s1"); len(got) != 0 {
		t.Fatalf("DB 不可用时绑定历史应返回空: %v", got)
	}

	s := &Server{App: &app.App{}}
	for _, route := range []string{"dispatch_audit_list", "dispatch_session_bindings"} {
		req := httptest.NewRequest(http.MethodGet, "/api/admin?route="+route+"&session_id=s1", nil)
		rec := httptest.NewRecorder()
		s.adminDispatch(rec, req, route, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s DB 不可用应 200 空列表，实际 %d: %s", route, rec.Code, rec.Body.String())
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/api/admin?route=dispatch_logs&session_id=s1", nil)
	rec := httptest.NewRecorder()
	s.adminDispatch(rec, req, "dispatch_logs", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("dispatch_logs DB 不可用应 200 空列表，实际 %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAdminDispatchCircuitAndHealthOffline(t *testing.T) {
	s := &Server{App: &app.App{}}

	// 非法 scope 被拒
	rec := httptest.NewRecorder()
	s.adminDispatch(rec, httptest.NewRequest(http.MethodGet, "/api/admin?route=dispatch_circuit_status&scope=bad", nil), "dispatch_circuit_status", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 scope 应 400，实际 %d", rec.Code)
	}

	// 合法 scope 在无 Redis 时返回空列表
	rec = httptest.NewRecorder()
	s.adminDispatch(rec, httptest.NewRequest(http.MethodGet, "/api/admin?route=dispatch_circuit_status&scope=channel", nil), "dispatch_circuit_status", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("熔断状态查询应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}

	// 手动恢复在无 Redis 时返回中文错误
	rec = httptest.NewRecorder()
	s.adminDispatch(rec, httptest.NewRequest(http.MethodPost, "/api/admin?route=dispatch_circuit_reset", strings.NewReader(`{"scope":"channel","id":3}`)), "dispatch_circuit_reset", nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Redis") {
		t.Fatalf("无 Redis 手动恢复应 400 中文错误，实际 %d: %s", rec.Code, rec.Body.String())
	}

	// 健康状态查询（无 DB/Redis 返回 unknown 结构）
	rec = httptest.NewRecorder()
	s.adminDispatch(rec, httptest.NewRequest(http.MethodGet, "/api/admin?route=dispatch_health_status&scope=channel&id=1", nil), "dispatch_health_status", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("健康状态查询应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
}
