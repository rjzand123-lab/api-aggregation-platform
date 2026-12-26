// 阶段 7 T7.3 角色管理接口功能测试（adminrbac.go）：
// 角色列表/权限点列表/新建/更新/删除/分配，以及超管专属约束。
//
// 依赖本机 MySQL（adminPermTestApp 连不上则跳过）；测试自建专用角色/管理员，
// 用后即删，不碰既有角色行。
package httpsrv

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"aiapigo/internal/app"
)

// adminRBACCall 带 JSON body 的管理接口调用（POST + CSRF）；返回 recorder
func adminRBACCall(s *Server, adminID int, route string, body map[string]any) *httptest.ResponseRecorder {
	sess, sid := s.sess.create(adminID, "admin-"+app.Itoa(adminID), "admin")
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/admin?route="+route, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: adminCookieName, Value: sid})
	req.Header.Set("X-CSRF-Token", sess.CSRF)
	rec := httptest.NewRecorder()
	s.handleAdminAPI(rec, req)
	return rec
}

// decodeOK 解析 apiOK 信封的 data 字段
func decodeOK(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var env struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("解析响应失败: %v (%s)", err, rec.Body.String())
	}
	if !env.OK {
		t.Fatalf("ok=false: %s", rec.Body.String())
	}
	return env.Data
}

// TestAdminRoleLifecycle 超管建角色 → 列表可见 → 更新权限 → 分配 → 删除
func TestAdminRoleLifecycle(t *testing.T) {
	s := adminPermTestApp(t)
	super := adminTestFixture(t, s, 0) // role_id NULL = 超管

	code := "rbaclife_" + app.Itoa(int(time.Now().UnixNano()%1e6))
	rec := adminRBACCall(s, super, "admin_role_create", map[string]any{
		"name": "生命周期角色", "code": code, "remark": "测试",
		"perms": []string{"keys:read", "users:read"},
	})
	data := decodeOK(t, rec)
	roleID := int(data["id"].(float64))
	if roleID <= 0 {
		t.Fatalf("新建角色应返回 id，得到 %v", data)
	}
	t.Cleanup(func() {
		_, _, _ = s.App.DB.Exec("DELETE FROM admin_role_permissions WHERE role_id = ?", roleID)
		_, _, _ = s.App.DB.Exec("DELETE FROM admin_roles WHERE id = ?", roleID)
	})

	// 列表包含新角色，权限点齐全
	rec = adminCall(s, super, http.MethodGet, "admin_role_list")
	data = decodeOK(t, rec)
	roles, _ := data["roles"].([]any)
	found := false
	for _, r := range roles {
		m, _ := r.(map[string]any)
		if int(m["id"].(float64)) == roleID {
			found = true
			if m["code"] != code || m["is_system"] != false {
				t.Errorf("新角色字段不符: %v", m)
			}
		}
	}
	if !found {
		t.Fatal("角色列表里找不到刚建的角色")
	}

	// 更新权限点
	rec = adminRBACCall(s, super, "admin_role_update", map[string]any{
		"id": roleID, "name": "生命周期角色2", "perms": []string{"keys:read", "keys:write"},
	})
	decodeOK(t, rec)
	perms, err := s.App.AdminRolePerms(roleID)
	if err != nil || len(perms) != 2 {
		t.Fatalf("更新后权限点应为 2 个，得到 %v (err=%v)", perms, err)
	}

	// 分配角色给管理员
	admin := adminTestFixture(t, s, 0)
	rec = adminRBACCall(s, super, "admin_role_assign", map[string]any{"admin_id": admin, "role_id": roleID})
	decodeOK(t, rec)
	if s.App.AdminHasPerm(admin, "keys:write") {
		// 注意：该角色含 keys:write，分配后应能命中
	} else {
		t.Fatal("分配角色后应能命中 keys:write")
	}
	if s.App.AdminHasPerm(admin, "settings:write") {
		t.Fatal("新角色未授权 settings:write，不应命中")
	}

	// 删除角色前仍需解除绑定（AdminRoleDelete 被引用时拒绝）
	if rec := adminRBACCall(s, super, "admin_role_delete", map[string]any{"id": roleID}); rec.Code == http.StatusOK {
		t.Fatal("仍被管理员引用的角色应拒绝删除")
	}
	if !strings.Contains(adminRBACCall(s, super, "admin_role_delete", map[string]any{"id": roleID}).Body.String(), "仍有") {
		t.Errorf("被引用角色的拒绝文案不符")
	}
	// 解除绑定后删除成功（query 形式也支持，见 adminRoleDelete）
	rec = adminRBACCall(s, super, "admin_role_assign", map[string]any{"admin_id": admin, "role_id": 0})
	decodeOK(t, rec)
	rec = adminQueryCall(s, super, "admin_role_delete", "id="+app.Itoa(roleID))
	decodeOK(t, rec)
}

// adminQueryCall 用 query string 传参的管理接口调用（删除类路由用）
func adminQueryCall(s *Server, adminID int, route, rawQuery string) *httptest.ResponseRecorder {
	sess, sid := s.sess.create(adminID, "admin-"+app.Itoa(adminID), "admin")
	req := httptest.NewRequest(http.MethodPost, "/api/admin?route="+route+"&"+rawQuery, nil)
	req.AddCookie(&http.Cookie{Name: adminCookieName, Value: sid})
	req.Header.Set("X-CSRF-Token", sess.CSRF)
	rec := httptest.NewRecorder()
	s.handleAdminAPI(rec, req)
	return rec
}

// TestAdminPermListReturnsWhitelist 权限点列表 = 白名单（含 '*' 标记）
func TestAdminPermListReturnsWhitelist(t *testing.T) {
	s := adminPermTestApp(t)
	super := adminTestFixture(t, s, 0)
	data := decodeOK(t, adminCall(s, super, http.MethodGet, "admin_perm_list"))
	perms, _ := data["perms"].([]any)
	if len(perms) != len(app.AdminPermissionCodes) {
		t.Fatalf("权限点列表 %d 条，白名单 %d 条", len(perms), len(app.AdminPermissionCodes))
	}
	if data["all"] != app.AdminPermAll {
		t.Errorf("all 字段应为 %q，得到 %v", app.AdminPermAll, data["all"])
	}
}

// TestAdminRoleAssignUnknownRoleFails 分配不存在的角色必须失败（不静默）
func TestAdminRoleAssignUnknownRoleFails(t *testing.T) {
	s := adminPermTestApp(t)
	super := adminTestFixture(t, s, 0)
	admin := adminTestFixture(t, s, 0)
	rec := adminRBACCall(s, super, "admin_role_assign", map[string]any{"admin_id": admin, "role_id": 999999999})
	if rec.Code == http.StatusOK {
		t.Fatal("分配不存在的角色应失败")
	}
	if !strings.Contains(rec.Body.String(), "角色不存在") {
		t.Errorf("错误文案不符: %s", rec.Body.String())
	}
}

// TestAdminRoleCreateRejectsBadPerms 白名单外权限点与 '*' 普通角色必须拒绝
func TestAdminRoleCreateRejectsBadPerms(t *testing.T) {
	s := adminPermTestApp(t)
	super := adminTestFixture(t, s, 0)
	code := "rbacbad_" + app.Itoa(int(time.Now().UnixNano()%1e6))

	rec := adminRBACCall(s, super, "admin_role_create", map[string]any{
		"name": "坏角色", "code": code, "perms": []string{"users:superpower"},
	})
	if rec.Code == http.StatusOK {
		t.Fatal("白名单外权限点应拒绝创建")
	}
	rec = adminRBACCall(s, super, "admin_role_create", map[string]any{
		"name": "带星", "code": code + "s", "perms": []string{"*"},
	})
	if rec.Code == http.StatusOK {
		t.Fatal("普通角色不允许授予 '*'")
	}
}

// TestAdminRBACRequiresSuperAdmin 非超管（含 admin:read、空角色）一律 403
func TestAdminRBACRequiresSuperAdmin(t *testing.T) {
	s := adminPermTestApp(t)
	// 角色只含管理读（不是 manage）
	readRole := adminTestRole(t, s, "rbacrd", []string{"admin:read"})
	readAdmin := adminTestFixture(t, s, readRole)
	for _, route := range []string{"admin_role_list", "admin_perm_list", "admin_admin_list"} {
		rec := adminCall(s, readAdmin, http.MethodGet, route)
		if rec.Code != http.StatusForbidden {
			t.Errorf("持 admin:read 的管理员调 %s 应 403，实际 %d", route, rec.Code)
		}
	}
	// 匿名（无 Cookie）→ 401，不是 403/404（不泄露路由）
	req := httptest.NewRequest(http.MethodGet, "/api/admin?route=admin_role_list", nil)
	rec := httptest.NewRecorder()
	s.handleAdminAPI(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("匿名调角色管理应 401，实际 %d", rec.Code)
	}
}
