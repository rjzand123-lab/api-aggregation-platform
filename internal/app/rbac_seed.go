// 阶段 7：后台 RBAC 内置角色种子（幂等 upsert）。
// 角色行已存在时仅在权限表完全为空时补默认权限，已有配置不覆盖；权限点只写白名单。
package app

import (
	"sort"
	"strings"

	"aiapigo/internal/mydb"
)

// BuiltinRole 内置角色种子描述
type BuiltinRole struct {
	Code   string
	Name   string
	Remark string
	// All 为 true 表示该角色持 '*' 通配（仅 super_admin）
	All bool
	// Perms 除通配外的显式权限点；空 + All=false 表示「由 readPerms 推导全量只读」
	Perms []string
	// ReadOnly 为 true 时追加白名单里所有 :read（只读角色）
	ReadOnly bool
}

// BuiltinRoles 四个内置角色（§3.1）：顺序即界面展示顺序
func BuiltinRoles() []BuiltinRole {
	return []BuiltinRole{
		{Code: RoleSuperAdmin, Name: "超级管理员", Remark: "全部权限（不可删除/不可降级）", All: true},
		{
			Code: RoleOperator, Name: "运营",
			Remark: "用户/密钥/源/模型读写，不含设置、财务与管理员管理",
			Perms: []string{
				"users:read", "users:write", "users:delete",
				"keys:read", "keys:write", "keys:delete",
				"sources:read", "sources:write", "sources:delete",
				"models:read", "models:write", "models:delete",
			},
		},
		{
			Code: RoleFinance, Name: "财务",
			Remark: "订单/退款/余额/审计只读，退款可写",
			Perms: []string{
				"orders:read", "refunds:read", "refunds:write",
				"finance:read", "audit:read",
			},
		},
		{Code: RoleReadonly, Name: "只读", Remark: "全部只读权限", ReadOnly: true},
	}
}

// resolveBuiltinPerms 把内置角色描述展开为最终权限点集合
//
// 只读角色走白名单现取（白名单新增 :read 自动覆盖）；显式列表写死的值
// 在校验阶段过滤掉非白名单项（防御性：白名单删条目后残留的引用不至于让种子失败）。
func resolveBuiltinPerms(r BuiltinRole) []string {
	if r.All {
		return []string{AdminPermAll}
	}
	set := map[string]bool{}
	if r.ReadOnly {
		for _, p := range AdminPermissionCodes {
			if strings.HasSuffix(p.Code, ":read") {
				set[p.Code] = true
			}
		}
	}
	for _, p := range r.Perms {
		if AdminPermCodeValid(p) {
			set[p] = true
		}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// EnsureBuiltinRoles 幂等写入四个内置角色与权限点（启动迁移挂载调用）
//
// 返回新建的角色数。已存在的系统角色不覆盖名称/备注与权限点（见文件头）。
// DB 不可用返回 error 由调用方记日志不阻断启动（下次启动重试）。
func (a *App) EnsureBuiltinRoles() (int, error) {
	if a == nil || a.DB == nil {
		return 0, nil
	}
	created := 0
	for _, r := range BuiltinRoles() {
		ok, err := a.ensureBuiltinRole(r)
		if err != nil {
			return created, err
		}
		if ok {
			created++
		}
	}
	return created, nil
}

// ensureBuiltinRole 单个内置角色：缺行插入 + 写权限；已有行仅在无权限时补权
func (a *App) ensureBuiltinRole(r BuiltinRole) (bool, error) {
	roleID := 0
	created := false
	row, err := a.DB.QueryRow("SELECT id, is_system FROM admin_roles WHERE code = ? LIMIT 1", r.Code)
	switch err {
	case nil:
		roleID = intOf(row, "id")
		// 系统内置标记是「不可删/不可被普通角色管理」的判据，缺了要补上
		if intOf(row, "is_system") != 1 {
			if _, _, e := a.DB.Exec("UPDATE admin_roles SET is_system = 1 WHERE id = ?", roleID); e != nil {
				return false, e
			}
		}
	case mydb.ErrNoRows:
		_, newID, ierr := a.DB.Exec(
			"INSERT INTO admin_roles (name, code, remark, is_system) VALUES (?, ?, ?, 1)",
			r.Name, r.Code, r.Remark)
		if ierr != nil {
			return false, ierr
		}
		roleID = int(newID)
		created = true
	default:
		return false, err
	}
	if roleID <= 0 {
		return created, nil
	}
	// 已有任何权限点 → 视为已初始化（人工可能改过），不覆盖
	// 只看「权限表是否为空」，不看具体内容：seed 中断留下的部分行
	// 也会被视为已初始化，由管理员在角色管理里补齐——宁可人工补，不覆盖配置。
	cntRow, cerr := a.DB.QueryRow("SELECT COUNT(*) AS n FROM admin_role_permissions WHERE role_id = ?", roleID)
	if cerr != nil {
		return created, cerr
	}
	if intOf(cntRow, "n") > 0 {
		return created, nil
	}
	for _, p := range resolveBuiltinPerms(r) {
		// INSERT IGNORE：并发启动（多实例同时迁移）下同一 (role_id, perm) 冲突不报错
		if _, _, e := a.DB.Exec(
			"INSERT IGNORE INTO admin_role_permissions (role_id, perm) VALUES (?, ?)", roleID, p); e != nil {
			return created, e
		}
	}
	return created, nil
}
