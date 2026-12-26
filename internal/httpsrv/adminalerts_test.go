// 阶段 8 T8.14：管理端告警接口参数解析与路由权限登记测试。
package httpsrv

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestAlertListParams 列表参数：status 过滤/非法回落、limit 钳制 1..200 默认 50、offset。
func TestAlertListParams(t *testing.T) {
	mk := func(q string) *http.Request {
		return httptest.NewRequest(http.MethodGet, "/api/admin?route=alerts_list&"+q, nil)
	}
	if st, lim, off := alertListParams(mk("")); st != -1 || lim != 50 || off != 0 {
		t.Fatalf("默认应 status=-1 limit=50 offset=0，实际 %d/%d/%d", st, lim, off)
	}
	if st, lim, _ := alertListParams(mk("status=0&limit=999")); st != 0 || lim != 200 {
		t.Fatalf("status=0 limit 上限 200，实际 %d/%d", st, lim)
	}
	if st, _, _ := alertListParams(mk("status=2")); st != 2 {
		t.Fatalf("status=2 应保留，实际 %d", st)
	}
	if st, _, _ := alertListParams(mk("status=9")); st != -1 {
		t.Fatalf("非法 status 应回落 -1，实际 %d", st)
	}
	if st, _, _ := alertListParams(mk("status=all")); st != -1 {
		t.Fatalf("status=all 应回落 -1，实际 %d", st)
	}
	if _, lim, off := alertListParams(mk("limit=1&offset=30")); lim != 1 || off != 30 {
		t.Fatalf("limit=1 offset=30，实际 %d/%d", lim, off)
	}
}

// TestAdminP8RoutesRegistered 阶段 8 新增管理端路由登记齐全、权限点正确、只读标记符合预期。
func TestAdminP8RoutesRegistered(t *testing.T) {
	want := map[string]struct {
		ro   bool
		perm string
	}{
		"alerts_list":     {true, "risk:read"},
		"alert_ack":       {false, "risk:write"},
		"alert_rules_get": {true, "risk:read"},
		"alert_rules_set": {false, "risk:write"},
		"diagnose_errors": {true, "audit:read"},
		"token_diff":      {true, "audit:read"},
		"provider_stats":  {true, "audit:read"},
		"usage_stats":     {true, "audit:read"},
	}
	for route, w := range want {
		entry, ok := adminHandlers[route]
		if !ok {
			t.Errorf("路由 %s 未登记", route)
			continue
		}
		if entry.h == nil {
			t.Errorf("路由 %s 缺 handler", route)
		}
		if entry.ro != w.ro {
			t.Errorf("路由 %s ro=%v，期望 %v", route, entry.ro, w.ro)
		}
		if entry.pub {
			t.Errorf("路由 %s 不应是公开路由", route)
		}
		if got := entry.permCode(route); got != w.perm {
			t.Errorf("路由 %s 权限点=%q，期望 %q", route, got, w.perm)
		}
	}
}
