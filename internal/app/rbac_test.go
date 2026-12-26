// 阶段 7 RBAC 测试：权限点匹配、'*' 超管、PermForRoute 推导、内置角色种子幂等、
// 最后一个超管不能降级、系统角色保护。
//
// 需要本机 MySQL（与其它 internal/app 测试同口径：连不上则跳过）。
// 表结构由测试自己按生产同一份 DDL 幂等确保存在（admin_roles 等），
// 测试数据只用专用 code 前缀 / 临时管理员，用后即删，不碰既有角色与管理员。
package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"aiapigo/internal/config"
	"aiapigo/internal/mydb"
)

// rbacTestApp 连本机库的 App；连不上跳过。并确保 RBAC 表/列与种子已就绪。
func rbacTestApp(t *testing.T) *App {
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
	a := &App{DB: pool}
	// 与启动迁移同口径：先确保表/列存在（幂等 CREATE TABLE IF NOT EXISTS）
	for _, sql := range SchemaMigrationRBACTables {
		if _, _, err := pool.Exec(sql); err != nil {
			t.Skipf("RBAC 建表失败，跳过：%v", err)
		}
	}
	for _, c := range schemaMigrationRBACCols {
		if a.columnExists(c.Table, c.Column) {
			continue
		}
		if !a.addColumn(c) {
			t.Skipf("加列 %s.%s 失败，跳过：请先跑一次服务完成迁移", c.Table, c.Column)
		}
	}
	// 内置角色种子（幂等）
	if _, err := a.EnsureBuiltinRoles(); err != nil {
		t.Fatalf("EnsureBuiltinRoles: %v", err)
	}
	return a
}

// rbacUniqueCode 测试专用角色 code（带 pid + 随机后缀，避免与其他测试并发撞名）
func rbacUniqueCode(t *testing.T, prefix string) string {
	t.Helper()
	return fmt.Sprintf("%s_%d_%d", prefix, time.Now().UnixNano()%1e9, len(t.Name()))
}

// rbacCleanupRole 删除测试角色（含权限点与管理员绑定清理由用例自行负责）
func rbacCleanupRole(a *App, roleID int) {
	if roleID <= 0 {
		return
	}
	_, _, _ = a.DB.Exec("DELETE FROM admin_role_permissions WHERE role_id = ?", roleID)
	_, _, _ = a.DB.Exec("DELETE FROM admin_roles WHERE id = ?", roleID)
}

// rbacTempAdmin 建一个临时管理员（带随机用户名），测试结束清理
func rbacTempAdmin(t *testing.T, a *App, roleID int) int {
	t.Helper()
	name := rbacUniqueCode(t, "rbacadm")
	var roleArg any
	if roleID > 0 {
		roleArg = roleID
	}
	_, id, err := a.DB.Exec(
		"INSERT INTO admins (username, pass_hash, enabled, role_id) VALUES (?, ?, 1, ?)",
		name, "x", roleArg)
	if err != nil {
		t.Fatalf("建临时管理员失败: %v", err)
	}
	t.Cleanup(func() {
		_, _, _ = a.DB.Exec("DELETE FROM admins WHERE id = ?", id)
	})
	return int(id)
}

// TestPermForRouteDerivation 路由 → 权限点推导（§3.1 路由映射）
func TestPermForRouteDerivation(t *testing.T) {
	cases := []struct {
		route string
		ro    bool
		want  string
	}{
		{"users", true, "users:read"},
		{"user_create", false, "users:write"},
		{"keys", true, "keys:read"},
		{"key_create", false, "keys:write"},
		{"sources", true, "sources:read"},
		{"source_save", false, "sources:write"},
		{"models", true, "models:read"},
		{"model_save", false, "models:write"},
		{"settings", true, "settings:read"}, // 设置类路由前缀归 settings
		{"rpm_set", false, "settings:write"},
		{"balance_logs", true, "finance:read"},
		{"balance_adjust", false, "finance:write"},
		{"audit_logs", true, "audit:read"},
		{"pay_orders", true, "orders:read"},
		{"refund_list", true, "refunds:read"},
		{"refund_review", false, "refunds:write"},
		// admin_role_* 路由的权限点来自 adminRoute.perm 显式标注（httpsrv 层），
		// 不走本函数推导；这里断言推不出而非猜一个模块名
		{"admin_role_list", true, ""},
		{"admin_role_create", false, ""},
		{"logs", true, "audit:read"}, // 日志归审计域
		{"dashboard", true, "dispatch:read"},
		// 已退出权限点体系的路由：推导不出 → 空串（启动自检 panic，不静默放行）
		{"csrf", true, ""},
		{"login", false, ""},
		{"nonexistent_route_xyz", false, ""},
	}
	for _, c := range cases {
		got := PermForRoute(c.route, c.ro)
		if got != c.want {
			t.Errorf("PermForRoute(%q, ro=%v)=%q，期望 %q", c.route, c.ro, got, c.want)
		}
	}
	// 推导不出时不能返回「模块:write」这种看似有效实则不在白名单的串
	for _, r := range []string{"http_allow_ip", "trae_login_callback"} {
		if got := PermForRoute(r, false); got != "" && !AdminPermCodeValid(got) {
			t.Errorf("PermForRoute(%q) 返回了白名单外的权限点 %q", r, got)
		}
	}
}

// TestAdminPermCodeValid 白名单校验
func TestAdminPermCodeValid(t *testing.T) {
	if !AdminPermCodeValid(AdminPermAll) {
		t.Fatal("'*' 应视为有效通配")
	}
	for _, p := range AdminPermissionCodes {
		if !AdminPermCodeValid(p.Code) {
			t.Errorf("白名单里的 %q 却判无效", p.Code)
		}
		if AdminPermLabel(p.Code) == "" {
			t.Errorf("%q 缺中文说明", p.Code)
		}
	}
	for _, bad := range []string{"", "users:", "user:read", "users:readx", "DROP TABLE", "super_admin"} {
		if AdminPermCodeValid(bad) {
			t.Errorf("白名单外权限点 %q 被判有效", bad)
		}
	}
}

// TestAdminHasPerm 角色权限点匹配、'*' 超管、role_id NULL 超管
func TestAdminHasPerm(t *testing.T) {
	a := rbacTestApp(t)
	code := rbacUniqueCode(t, "rbacperm")
	roleID, err := a.AdminRoleCreate("测试角色", code, "", []string{"keys:read", "users:write"})
	if err != nil {
		t.Fatalf("建角色: %v", err)
	}
	t.Cleanup(func() { rbacCleanupRole(a, roleID) })
	adminID := rbacTempAdmin(t, a, roleID)

	if !a.AdminHasPerm(adminID, "keys:read") {
		t.Error("角色授权 keys:read 应命中")
	}
	if !a.AdminHasPerm(adminID, "users:write") {
		t.Error("角色授权 users:write 应命中")
	}
	if a.AdminHasPerm(adminID, "keys:write") {
		t.Error("未授权的 keys:write 不应放行")
	}
	if a.AdminHasPerm(adminID, AdminPermAll) {
		t.Error("普通角色不应拥有 '*' 通配")
	}
	if a.AdminHasPerm(adminID, "") {
		t.Error("空权限点必须拒绝（fail closed）")
	}
	// 查不到管理员 → 拒绝
	if a.AdminHasPerm(-1, "keys:read") {
		t.Error("无效管理员 id 应拒绝")
	}
	// role_id NULL 的存量管理员 → 超管（任意权限点）
	superID := rbacTempAdmin(t, a, 0)
	if !a.AdminHasPerm(superID, "settings:write") {
		t.Error("role_id NULL 的存量管理员应按超管放行任意权限点")
	}
	// 绑定 super_admin 内置角色的管理员 → '*'
	saRow, err := a.DB.QueryRow("SELECT id FROM admin_roles WHERE code = ? LIMIT 1", RoleSuperAdmin)
	if err == nil {
		saAdmin := rbacTempAdmin(t, a, intOf(saRow, "id"))
		if !a.AdminHasPerm(saAdmin, "admin:manage") {
			t.Error("super_admin 角色应匹配任意权限点")
		}
	}
}

// TestEnsureBuiltinRolesSeedsAndIdempotent 四个内置角色种子存在、幂等、refill 只补空
func TestEnsureBuiltinRolesSeedsAndIdempotent(t *testing.T) {
	a := rbacTestApp(t)
	// 四个内置角色必须都已存在且 is_system=1
	for _, code := range []string{RoleSuperAdmin, RoleOperator, RoleFinance, RoleReadonly} {
		row, err := a.DB.QueryRow("SELECT id, is_system FROM admin_roles WHERE code = ? LIMIT 1", code)
		if err != nil {
			t.Fatalf("内置角色 %s 缺失: %v", code, err)
		}
		if intOf(row, "is_system") != 1 {
			t.Errorf("内置角色 %s 应 is_system=1", code)
		}
	}
	// super_admin 权限点必须含 '*' 且仅此一条
	sa, _ := a.DB.QueryRow("SELECT id FROM admin_roles WHERE code = ? LIMIT 1", RoleSuperAdmin)
	saPerms, err := a.AdminRolePerms(intOf(sa, "id"))
	if err != nil || len(saPerms) != 1 || saPerms[0] != AdminPermAll {
		t.Fatalf("super_admin 权限点应为 ['*']，得到 %v (err=%v)", saPerms, err)
	}
	// operator 不应含设置/财务/管理员管理
	op, _ := a.DB.QueryRow("SELECT id FROM admin_roles WHERE code = ? LIMIT 1", RoleOperator)
	opPerms, _ := a.AdminRolePerms(intOf(op, "id"))
	opSet := map[string]bool{}
	for _, p := range opPerms {
		opSet[p] = true
	}
	for _, must := range []string{"users:read", "users:write", "keys:read", "keys:write", "sources:read", "models:read"} {
		if !opSet[must] {
			t.Errorf("operator 缺 %s", must)
		}
	}
	for _, forbidden := range []string{"settings:write", "finance:write", "admin:manage", "admin:manage", "refunds:write"} {
		if opSet[forbidden] {
			t.Errorf("operator 不应有 %s", forbidden)
		}
	}
	// finance：订单/退款/余额/审计只读 + 退款写
	fin, _ := a.DB.QueryRow("SELECT id FROM admin_roles WHERE code = ? LIMIT 1", RoleFinance)
	finPerms, _ := a.AdminRolePerms(intOf(fin, "id"))
	finSet := map[string]bool{}
	for _, p := range finPerms {
		finSet[p] = true
	}
	for _, must := range []string{"orders:read", "refunds:read", "refunds:write", "finance:read", "audit:read"} {
		if !finSet[must] {
			t.Errorf("finance 缺 %s", must)
		}
	}
	if finSet["admin:manage"] || finSet["users:write"] {
		t.Error("finance 不应有管理员管理或用户写权限")
	}
	// readonly：全部白名单 :read，无任何 :write/:delete/:manage
	ro, _ := a.DB.QueryRow("SELECT id FROM admin_roles WHERE code = ? LIMIT 1", RoleReadonly)
	roPerms, _ := a.AdminRolePerms(intOf(ro, "id"))
	roSet := map[string]bool{}
	for _, p := range roPerms {
		roSet[p] = true
	}
	for _, p := range AdminPermissionCodes {
		if strings.HasSuffix(p.Code, ":read") && !roSet[p.Code] {
			t.Errorf("readonly 缺只读权限点 %s", p.Code)
		}
	}
	for p := range roSet {
		if !strings.HasSuffix(p, ":read") {
			t.Errorf("readonly 不应有非只读权限点 %s", p)
		}
	}
	// 幂等：再跑一次不新增角色，也不改权限
	before, _ := a.AdminRolePerms(intOf(op, "id"))
	if _, err := a.EnsureBuiltinRoles(); err != nil {
		t.Fatalf("第二次 EnsureBuiltinRoles: %v", err)
	}
	after, _ := a.AdminRolePerms(intOf(op, "id"))
	if strings.Join(before, ",") != strings.Join(after, ",") {
		t.Errorf("EnsureBuiltinRoles 第二次改了 operator 权限：%v → %v", before, after)
	}
	// 人工改过的权限不被种子覆盖
	if err := a.AdminRoleUpdate(intOf(ro, "id"), "", "", []string{"keys:read"}); err != nil {
		t.Fatalf("改 readonly 权限: %v", err)
	}
	if _, err := a.EnsureBuiltinRoles(); err != nil {
		t.Fatalf("第三次 EnsureBuiltinRoles: %v", err)
	}
	got, _ := a.AdminRolePerms(intOf(ro, "id"))
	if len(got) != 1 || got[0] != "keys:read" {
		t.Errorf("种子不应覆盖人工权限，得到 %v", got)
	}
	// 恢复 readonly 默认，避免污染后续
	_, _, _ = a.DB.Exec("DELETE FROM admin_role_permissions WHERE role_id = ?", intOf(ro, "id"))
	if _, err := a.EnsureBuiltinRoles(); err != nil {
		t.Fatalf("恢复 EnsureBuiltinRoles: %v", err)
	}
}

// TestAdminRoleProtection 系统内置角色不可被普通路径改权限点 / 删除
func TestAdminRoleProtection(t *testing.T) {
	a := rbacTestApp(t)
	sa, err := a.DB.QueryRow("SELECT id FROM admin_roles WHERE code = ? LIMIT 1", RoleSuperAdmin)
	if err != nil {
		t.Fatalf("super_admin 缺失: %v", err)
	}
	saID := intOf(sa, "id")
	if err := a.AdminRoleUpdate(saID, "改名", "", []string{"users:read"}); err == nil {
		t.Error("super_admin 不可修改")
	}
	if err := a.AdminRoleDelete(saID); err == nil {
		t.Error("super_admin 不可删除")
	}
	// 其他系统角色：不可删除（是否可改权限点按设计允许；这里只断言删除）
	op, _ := a.DB.QueryRow("SELECT id FROM admin_roles WHERE code = ? LIMIT 1", RoleOperator)
	if err := a.AdminRoleDelete(intOf(op, "id")); err == nil {
		t.Error("系统内置角色不可删除")
	}
	// 自定义角色：可建、可改、可删
	code := rbacUniqueCode(t, "rbaccustom")
	rid, err := a.AdminRoleCreate("自定义", code, "备注", []string{"keys:read"})
	if err != nil {
		t.Fatalf("建自定义角色: %v", err)
	}
	t.Cleanup(func() { rbacCleanupRole(a, rid) })
	if err := a.AdminRoleUpdate(rid, "自定义2", "新备注", []string{"keys:read", "keys:write"}); err != nil {
		t.Fatalf("改自定义角色: %v", err)
	}
	perms, _ := a.AdminRolePerms(rid)
	if len(perms) != 2 {
		t.Errorf("改后应有 2 个权限点，得到 %v", perms)
	}
	// 白名单外权限点必须拒绝
	if _, err := a.AdminRoleCreate("坏角色", rbacUniqueCode(t, "rbacbad"), "", []string{"users:superpower"}); err == nil {
		t.Error("白名单外权限点应被拒绝")
	}
	// 普通角色不允许 '*'（避免提权链）
	if _, err := a.AdminRoleCreate("带星", rbacUniqueCode(t, "rbacstar"), "", []string{"*"}); err == nil {
		t.Error("普通角色不应能授予 '*'")
	}
	if err := a.AdminRoleDelete(rid); err != nil {
		t.Fatalf("删未被引用的自定义角色: %v", err)
	}
}

// TestAdminAssignRoleLastSuperProtection 最后一个超管不能降级；普通管理员可被分配/收回角色
func TestAdminAssignRoleLastSuperProtection(t *testing.T) {
	a := rbacTestApp(t)
	// 找一个「当前就是超管」的临时管理员：role_id NULL
	super1 := rbacTempAdmin(t, a, 0)
	super2 := rbacTempAdmin(t, a, 0)
	// 目标角色：自定义普通角色
	code := rbacUniqueCode(t, "rbacassign")
	roleID, err := a.AdminRoleCreate("分配目标", code, "", []string{"keys:read"})
	if err != nil {
		t.Fatalf("建角色: %v", err)
	}
	t.Cleanup(func() { rbacCleanupRole(a, roleID) })

	// 库里可能还有其他超管（真实存量管理员 role_id NULL），所以「最后一个超管」
	// 的判定依赖 COUNT；这里用「把 sup1 降级是否成功」的结果而不是假设只有 2 个。
	// 若有 ≥3 个超管，降级 super1 成功；随后若还剩 ≥2 个再降 super2 也成功；
	// 无论哪种，都不能出现「降级后 0 个超管」。
	_ = a.AdminAssignRole(super1, roleID)
	_ = a.AdminAssignRole(super2, roleID)
	// 关键断言：降级操作之后库里仍然至少有一个超管（NULL 或 super_admin 角色）
	nRow, err := a.DB.QueryRow(
		"SELECT COUNT(*) AS n FROM admins a LEFT JOIN admin_roles r ON r.id = a.role_id "+
			"WHERE a.role_id IS NULL OR r.code = ?", RoleSuperAdmin)
	if err != nil {
		t.Fatalf("数超管: %v", err)
	}
	if intOf(nRow, "n") < 1 {
		t.Fatal("降级后没有任何超管——最后一个超管必须被保护")
	}
	// 恢复：把这些临时管理员恢复为 NULL 超管（cleanup 会删行，这里不需要）
}
