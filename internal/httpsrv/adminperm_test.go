// 阶段 7 T7.2 管理端路由权限校验测试（越权矩阵）。
//
// 覆盖 §6.2 越权测试矩阵中 RBAC 部分：
//   - 普通管理员（受限角色）调无权路由 → 403
//   - 超管 / '*' / role_id NULL 存量管理员 → 通过
//   - 只读角色调只读路由 → 允许；调写路由 → 403
//   - 未知路由 → 404（不泄露；403 只对已登录且已知路由出现）
//   - 自身会话路由（logout / me / admin_pass_change）不受角色限制
//
// 不依赖数据库的用例通过 adminRoute 与 permCode 的纯函数断言；需要 DB 的
// 路径（AdminHasPerm 的 COUNT/查表）用本机 MySQL，连不上则跳过。
package httpsrv

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"aiapigo/internal/app"
	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
)

// adminPermTestApp 连本机库的 Server 夹具；连不上 MySQL 则跳过。
// 确保 RBAC 表/列存在与内置角色种子（与启动迁移同口径，幂等）。
func adminPermTestApp(t *testing.T) *Server {
	t.Helper()
	cfg, err := config.Load("../..")
	if err != nil {
		t.Skipf("读不到配置，跳过：%v", err)
	}
	pool := mydb.Open(mydb.Config{
		Host: cfg.DB.Host, Port: cfg.DB.Port,
		User: cfg.DB.User, Pass: cfg.DB.Pass, DBName: cfg.DB.Name,
		Timeout: 5 * time.Second, PoolSize: 8,
	})
	if _, err := pool.Query("SELECT 1"); err != nil {
		t.Skipf("连不上 MySQL，跳过：%v", err)
	}
	a := &app.App{DB: pool}
	// 建表/补列：复用 app 的迁移清单（同包可见字段未导出，这里直接按 DDL 兜底）
	if _, _, err := pool.Exec("CREATE TABLE IF NOT EXISTS admin_roles (" +
		"id int(10) unsigned NOT NULL AUTO_INCREMENT, name varchar(50) NOT NULL DEFAULT '', " +
		"code varchar(50) NOT NULL, remark varchar(200) NOT NULL DEFAULT '', " +
		"is_system tinyint(4) NOT NULL DEFAULT 0, " +
		"created_at timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP, " +
		"updated_at timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP, " +
		"PRIMARY KEY (id), UNIQUE KEY uk_code (code)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4"); err != nil {
		t.Skipf("建 admin_roles 失败，跳过：%v", err)
	}
	if _, _, err := pool.Exec("CREATE TABLE IF NOT EXISTS admin_role_permissions (" +
		"role_id int(10) unsigned NOT NULL, perm varchar(64) NOT NULL, " +
		"PRIMARY KEY (role_id, perm), KEY idx_perm (perm)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4"); err != nil {
		t.Skipf("建 admin_role_permissions 失败，跳过：%v", err)
	}
	if len(mustCols(t, pool, "admins", "role_id")) == 0 {
		if _, _, err := pool.Exec("ALTER TABLE admins ADD COLUMN role_id int(10) unsigned DEFAULT NULL"); err != nil &&
			!strings.Contains(strings.ToLower(err.Error()), "duplicate") {
			t.Skipf("补 admins.role_id 失败，跳过：%v", err)
		}
	}
	if _, err := a.EnsureBuiltinRoles(); err != nil {
		t.Skipf("内置角色种子失败，跳过：%v", err)
	}
	return &Server{App: a, sess: newSessionStore()}
}

// mustCols 查表是否有某列（空切片=缺列）
func mustCols(t *testing.T, pool *mydb.Pool, table, col string) []map[string]any {
	t.Helper()
	rows, err := pool.Query("SHOW COLUMNS FROM " + table + " LIKE '" + col + "'")
	if err != nil {
		return nil
	}
	return rows
}

// adminTestFixture 建一个带角色的临时管理员，返回 adminID；测试结束删除
func adminTestFixture(t *testing.T, s *Server, roleID int) int {
	t.Helper()
	name := "rbacpm_" + app.Itoa(int(time.Now().UnixNano()%1e9)) + "_" + t.Name()
	if len(name) > 50 {
		name = name[:50]
	}
	var roleArg any
	if roleID > 0 {
		roleArg = roleID
	}
	_, id, err := s.App.DB.Exec(
		"INSERT INTO admins (username, pass_hash, enabled, role_id) VALUES (?, ?, 1, ?)",
		name, "x", roleArg)
	if err != nil {
		t.Fatalf("建临时管理员: %v", err)
	}
	t.Cleanup(func() { _, _, _ = s.App.DB.Exec("DELETE FROM admins WHERE id = ?", id) })
	return int(id)
}

// adminTestRole 建临时角色（权限点列表），测试结束清理
func adminTestRole(t *testing.T, s *Server, code string, perms []string) int {
	t.Helper()
	id, err := s.App.AdminRoleCreate("测试_"+code, code+"_"+app.Itoa(int(time.Now().UnixNano()%1e6)), "", perms)
	if err != nil {
		t.Fatalf("建测试角色 %s: %v", code, err)
	}
	t.Cleanup(func() {
		_, _, _ = s.App.DB.Exec("DELETE FROM admin_role_permissions WHERE role_id = ?", id)
		_, _, _ = s.App.DB.Exec("DELETE FROM admin_roles WHERE id = ?", id)
	})
	return id
}

// adminCall 以某管理员会话调用管理接口；返回 recorder
//
// 会话直接写进 s.sess（绕过登录），但带 admin Cookie 与 CSRF 头，
// 走的是 handleAdminAPI 的真实鉴权链。
func adminCall(s *Server, adminID int, method, route string) *httptest.ResponseRecorder {
	sess, sid := s.sess.create(adminID, "admin-"+app.Itoa(adminID), "admin")
	req := httptest.NewRequest(method, "/api/admin?route="+route, nil)
	req.AddCookie(&http.Cookie{Name: adminCookieName, Value: sid})
	req.Header.Set("X-CSRF-Token", sess.CSRF)
	rec := httptest.NewRecorder()
	s.handleAdminAPI(rec, req)
	return rec
}

// TestAdminPermMatrix 越权矩阵：普通管理员 403、超管通过、只读允许、写拒绝
func TestAdminPermMatrix(t *testing.T) {
	s := adminPermTestApp(t)

	// 只读角色：只含 keys:read
	roRole := adminTestRole(t, s, "rbacpm_ro", []string{"keys:read"})
	roAdmin := adminTestFixture(t, s, roRole)
	// 超管（NULL 存量管理员）
	superAdmin := adminTestFixture(t, s, 0)

	// 只读路由允许：keys 是 ro 路由且角色授权了 keys:read → 权限层放行
	// （200 表示放行到了处理器；处理器可能因测试库缺 T7.4 新增列回 500，
	//  那不是权限拒绝，只断言「没有 403/401」）
	if rec := adminCall(s, roAdmin, http.MethodGet, "keys"); rec.Code == http.StatusForbidden ||
		rec.Code == http.StatusUnauthorized {
		t.Fatalf("只读角色调只读路由应被权限层放行，实际 %d: %s", rec.Code, rec.Body.String())
	}
	// 写路由拒绝（POST；keys 写需要 keys:write，角色只有 keys:read）
	rec := adminCall(s, roAdmin, http.MethodPost, "key_create")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("只读角色调写路由应 403，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "无权限") {
		t.Errorf("403 文案应统一为「无权限」且不透露所需权限点: %s", rec.Body.String())
	}
	// 普通管理员调超管路由 → 403（角色管理整组 admin:manage）
	if rec := adminCall(s, roAdmin, http.MethodGet, "admin_role_list"); rec.Code != http.StatusForbidden {
		t.Fatalf("普通管理员调 admin_role_list 应 403，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if rec := adminCall(s, roAdmin, http.MethodPost, "admin_role_create"); rec.Code != http.StatusForbidden {
		t.Fatalf("普通管理员调 admin_role_create 应 403，实际 %d: %s", rec.Code, rec.Body.String())
	}
	// 超管全部通过（角色管理读 + 写路径；写用「无效参数」也必须是处理器的 400 而不是 403）
	if rec := adminCall(s, superAdmin, http.MethodGet, "admin_role_list"); rec.Code != http.StatusOK {
		t.Fatalf("超管调 admin_role_list 应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if rec := adminCall(s, superAdmin, http.MethodGet, "admin_perm_list"); rec.Code != http.StatusOK {
		t.Fatalf("超管调 admin_perm_list 应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if rec := adminCall(s, superAdmin, http.MethodGet, "admin_admin_list"); rec.Code != http.StatusOK {
		t.Fatalf("超管调 admin_admin_list 应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if rec := adminCall(s, superAdmin, http.MethodPost, "admin_role_create"); rec.Code == http.StatusForbidden {
		t.Fatalf("超管调 admin_role_create 不应被权限拒绝，实际 %d: %s", rec.Code, rec.Body.String())
	}
}

// TestAdminPermUnknownRoute404 未知路由仍 404（不因权限校验变成 403）
func TestAdminPermUnknownRoute404(t *testing.T) {
	s := adminPermTestApp(t)
	roRole := adminTestRole(t, s, "rbacpm_unk", []string{"keys:read"})
	roAdmin := adminTestFixture(t, s, roRole)
	rec := adminCall(s, roAdmin, http.MethodGet, "no_such_route_rbac")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("未知路由应 404，实际 %d: %s", rec.Code, rec.Body.String())
	}
}

// TestAdminSelfServedRoutesAlwaysAllowed 自身会话路由不受角色权限点限制
func TestAdminSelfServedRoutesAlwaysAllowed(t *testing.T) {
	s := adminPermTestApp(t)
	// 角色没有任何权限点也允许 logout / me / admin_pass_change
	emptyRole := adminTestRole(t, s, "rbacpm_empty", []string{})
	emptyAdmin := adminTestFixture(t, s, emptyRole)
	for _, route := range []string{"logout", "me"} {
		rec := adminCall(s, emptyAdmin, http.MethodGet, route)
		if rec.Code == http.StatusForbidden {
			t.Errorf("无权限角色调自身会话路由 %s 应放行，实际 %d: %s", route, rec.Code, rec.Body.String())
		}
	}
	// admin_pass_change 走 POST + CSRF：允许（不是 403 权限拒绝）
	rec := adminCall(s, emptyAdmin, http.MethodPost, "admin_pass_change")
	if rec.Code == http.StatusForbidden {
		t.Errorf("无权限角色改自己密码应放行（交给处理器校验旧密码）, 实际 %d: %s", rec.Code, rec.Body.String())
	}
}

// TestAdminPermAssertSelfCheckHelp 启动自检：每个非 pub 路由都有可推导权限点
func TestAdminPermAssertSelfCheck(t *testing.T) {
	assertAdminPerms() // 不应 panic
	for route, e := range adminHandlers {
		if e.pub {
			continue
		}
		code := e.permCode(route)
		if code == "" {
			t.Errorf("路由 %s 推不出权限点（启动自检会 panic）", route)
		}
		if !app.AdminPermCodeValid(code) {
			t.Errorf("路由 %s 的权限点 %q 不在白名单", route, code)
		}
	}
}

// TestAdminPermCodeExplicitPrecedence 显式 perm 标注优先于 ro 推导
func TestAdminPermCodeExplicitPrecedence(t *testing.T) {
	e := adminRoute{ro: true, perm: "admin:manage"}
	if got := e.permCode("logs"); got != "admin:manage" {
		t.Errorf("显式 perm 应优先，得到 %q", got)
	}
	// 无显式标注时按 ro 推导
	e2 := adminRoute{ro: true}
	if got := e2.permCode("keys"); got != "keys:read" {
		t.Errorf("ro 路由应推导 :read，得到 %q", got)
	}
	e3 := adminRoute{ro: false}
	if got := e3.permCode("key_create"); got != "keys:write" {
		t.Errorf("写路由应推导 :write，得到 %q", got)
	}
}

// TestAdminRBACRoutesRegistered 角色管理路由登记与 perm 标注（仅超管可调）
func TestAdminRBACRoutesRegistered(t *testing.T) {
	want := map[string]struct {
		ro   bool
		perm string
	}{
		"admin_role_list":   {true, "admin:manage"},
		"admin_perm_list":   {true, "admin:manage"},
		"admin_admin_list":  {true, "admin:manage"},
		"admin_role_create": {false, "admin:manage"},
		"admin_role_update": {false, "admin:manage"},
		"admin_role_delete": {false, "admin:manage"},
		"admin_role_assign": {false, "admin:manage"},
	}
	for route, w := range want {
		e, ok := adminHandlers[route]
		if !ok {
			t.Fatalf("RBAC 路由 %s 未登记", route)
		}
		if e.h == nil {
			t.Fatalf("RBAC 路由 %s 没有处理器", route)
		}
		if e.pub {
			t.Fatalf("RBAC 路由 %s 不应免登录", route)
		}
		if e.ro != w.ro {
			t.Errorf("RBAC 路由 %s ro=%v，期望 %v", route, e.ro, w.ro)
		}
		if e.perm != w.perm {
			t.Errorf("RBAC 路由 %s perm=%q，期望 %q", route, e.perm, w.perm)
		}
	}
}

// TestAdminRBACNonSuperDenied 非超管调角色管理路由一律 403（即便路由 perm 被改宽也靠处理器再判一次）
func TestAdminRBACNonSuperDenied(t *testing.T) {
	s := adminPermTestApp(t)
	// 给普通角色塞 admin:read（模拟「perm 被改宽」）：角色管理整组标
	// admin:manage，admin:read 不命中任何一条；处理器内的 adminRoleManage
	// 再兜一层（只认 * 或 admin:manage）。
	role := adminTestRole(t, s, "rbacpm_wide", []string{"admin:read"})
	admin := adminTestFixture(t, s, role)
	for _, route := range []string{"admin_role_list", "admin_role_create"} {
		rec := adminCall(s, admin, http.MethodPost, route)
		if rec.Code != http.StatusForbidden {
			t.Errorf("非超管调 %s 应 403，实际 %d", route, rec.Code)
		}
	}
	// admin:manage 被授予普通角色时，处理器层 adminRoleManage 也放行（该权限点
	// 本就是超管专属，授予即等同超管角色管理权——这是角色模型的语义，不是绕过）
	manageRole := adminTestRole(t, s, "rbacpm_manage", []string{"admin:manage"})
	manageAdmin := adminTestFixture(t, s, manageRole)
	rec := adminCall(s, manageAdmin, http.MethodGet, "admin_role_list")
	if rec.Code != http.StatusOK {
		t.Errorf("持有 admin:manage 的管理员调 admin_role_list 应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
}
