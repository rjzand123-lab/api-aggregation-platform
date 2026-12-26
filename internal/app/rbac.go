// 阶段 7：后台 RBAC 权限点、角色解析与角色管理服务层。
// 权限判定只认白名单 + '*' 通配（脏值不放行）；admins.role_id IS NULL 视为超管。
// 命名 `<模块>:<动作>`，路由按模块组归并；详见 docs/plan/phases/p7-security.md §3.1。
package app

import (
	"fmt"
	"strings"

	"aiapigo/internal/mydb"
)

// AdminPermAll 超管通配权限点（super_admin 的权限点，匹配任何权限）
const AdminPermAll = "*"

// 内置角色 code（系统内置，不可删除；super_admin 不可降级）
const (
	RoleSuperAdmin = "super_admin"
	RoleOperator   = "operator"
	RoleFinance    = "finance"
	RoleReadonly   = "readonly"
)

// AdminPermission 权限点描述（白名单条目）
type AdminPermission struct {
	Code  string // 如 users:read
	Label string // 中文说明，角色管理界面用
}

// AdminPermissionCodes 权限点白名单（唯一权威，按模块分组）
//
// 对应 docs/plan/phases/p7-security.md §3.1 的 `<模块>:<动作>` 命名。
// 新增权限点必须同时补进这里与 PermForRoute 的模块组，否则角色管理接口
// 保存不了它（白名单校验），运行时也不会命中（权限判定只认白名单）。
var AdminPermissionCodes = []AdminPermission{
	{"plugins:read", "查看插件与调用记录"},
	{"plugins:operate", "管理插件和审批授权"},
	{"worker:read", "查看任务与执行记录"},
	{"worker:operate", "管理任务和手动重跑"},
	// —— 用户 ——
	{"users:read", "查看用户/用户概览"},
	{"users:write", "创建/编辑用户、额度包与重置密码"},
	{"users:delete", "删除用户"},
	// —— 密钥 ——
	{"keys:read", "查看用户 API 密钥"},
	{"keys:write", "创建/启用/限额/改写用户密钥"},
	{"keys:delete", "删除用户 API 密钥"},
	// —— 源 / 供应商 ——
	{"sources:read", "查看渠道与源密钥"},
	{"sources:write", "新建/编辑/测试渠道与源密钥"},
	{"sources:delete", "删除渠道"},
	// —— 模型 ——
	{"models:read", "查看模型能力与模型绑定"},
	{"models:write", "编辑模型能力与模型绑定"},
	{"models:delete", "删除模型绑定/能力定义"},
	// —— 设置 ——
	{"settings:read", "查看系统设置"},
	{"settings:write", "修改系统设置"},
	// —— 财务 ——
	{"finance:read", "查看余额流水与对账"},
	{"finance:write", "调整余额/换算/对账执行"},
	{"finance:delete", "清理财务记录"},
	// —— 订单 / 退款 ——
	{"orders:read", "查看订单与卡密"},
	{"orders:write", "清理未支付订单、作废卡密"},
	{"refunds:read", "查看退款申请"},
	{"refunds:write", "审核退款申请"},
	// —— 审计 / 风控 ——
	{"audit:read", "查看资金审计与管理操作审计"},
	{"audit:write", "清理/维护管理日志与审计记录"},
	{"risk:read", "查看风控与风险事件"},
	{"risk:write", "处置风控事件"},
	// —— 管理员 ——
	{"admin:read", "查看管理员与角色"},
	{"admin:write", "编辑管理员"},
	{"admin:manage", "管理管理员与角色权限（超管专属）"},
	// —— 调度 / 反代 / 内容 / 商品 / 贡献 / 工单 ——
	{"dispatch:read", "查看调度与熔断状态"},
	{"dispatch:write", "修改调度配置与熔断恢复"},
	{"context:read", "查看上下文与思考诊断"},
	{"relay:read", "查看反代账号与反代状态"},
	{"relay:write", "操作反代账号登录与导入"},
	{"content:read", "查看公告/内容/内容安全配置"},
	{"content:write", "编辑公告/内容/内容安全配置"},
	{"products:read", "查看商品与价格"},
	{"products:write", "编辑商品与价格"},
	{"contrib:read", "查看贡献与评级"},
	{"contrib:write", "审核贡献与设置评级"},
	{"tickets:read", "查看工单"},
	{"tickets:write", "处理工单"},
}

// adminPermCodeSet 权限点白名单快照（包级变量先于 init 完成特化）
var adminPermCodeSet = func() map[string]string {
	m := make(map[string]string, len(AdminPermissionCodes))
	for _, p := range AdminPermissionCodes {
		m[p.Code] = p.Label
	}
	return m
}()

// AdminPermCodeValid 该权限点是否在白名单内（'*' 视为有效通配）
func AdminPermCodeValid(code string) bool {
	if code == AdminPermAll {
		return true
	}
	_, ok := adminPermCodeSet[code]
	return ok
}

// AdminPermLabel 权限点中文说明（未知返回空串）
func AdminPermLabel(code string) string {
	if code == AdminPermAll {
		return "全部权限"
	}
	return adminPermCodeSet[code]
}

// permRouteGroups 路由名首段 → 模块权限名（组）映射
//
// 按**模块组**归并而不是逐路由登记：路由表 200+ 条，逐条写一张平行表
// 必然漂移；按前缀归组只需维护 ~30 行。先匹配最长前缀（gkey_prefer_toggle
// 归 keys 而非 key），再按 ro 决定 :read/:write。
var permRouteGroups = []struct {
	Prefix string
	Module string
}{
	// 用户（users / user_* / user_plan_* 等）
	{"user", "users"}, {"users", "users"},
	// 密钥
	{"key", "keys"}, {"keys", "keys"},
	// 源 / 供应商 / 源密钥 / 源测试 / 反代上游
	{"source", "sources"}, {"sources", "sources"},
	{"provider", "sources"}, {"providers", "sources"},
	{"alipay_catalog", "sources"}, {"import_measured_budget", "sources"},
	// 模型 / 模型中心 / 供应商绑定
	{"model", "models"}, {"models", "models"},
	{"upstream_model", "models"}, {"abilities", "models"},
	// 调度 / 熔断 / 健康检查
	{"dispatch", "dispatch"},
	// 上下文诊断
	{"context", "context"},
	// 设置（含各分域 *_settings / *_set / pricing 类）
	{"setting", "settings"}, {"settings", "settings"},
	{"rpm_", "settings"}, {"quality_", "settings"}, {"probe_", "settings"},
	{"payload_", "settings"}, {"prompt_", "settings"}, {"cdn_", "settings"},
	{"log_", "settings"}, {"holiday_", "settings"}, {"pay_", "settings"},
	{"part_exhaust", "settings"}, {"plan_params", "settings"}, {"plan_recalc", "settings"},
	{"register_", "settings"}, {"session_", "settings"}, {"marketing_", "settings"},
	{"naming_", "settings"}, {"routing_", "settings"}, {"self_use", "settings"},
	{"debug", "settings"}, {"ui_display", "settings"}, {"moderation", "settings"},
	{"repetition_", "settings"}, {"proxy_", "settings"}, {"mihomo_", "settings"},
	{"account_proxy", "settings"}, {"plan_pricing", "settings"}, {"billing_switch", "settings"},
	// 财务（余额、对账、审计查询）
	{"balance", "finance"}, {"finance_", "finance"}, {"reconcile_", "finance"},
	{"key_quota", "finance"}, {"audit", "audit"},
	// 订单 / 卡密 / 退款
	{"pay_order", "orders"}, {"order", "orders"}, {"redeem", "orders"},
	{"refund", "refunds"},
	// 反代账号 / 反代厂商 / 反代列表
	{"relay_", "relay"}, {"wb_", "relay"}, {"trae_", "relay"},
	{"qoder_", "relay"}, {"qwencode_", "relay"}, {"kiro_", "relay"},
	{"geminicli_", "relay"}, {"iflow_", "relay"}, {"doubao_", "relay"},
	// 内容 / 公告 / 内容安全记录
	{"content", "content"}, {"announcement", "content"},
	// 工单
	{"ticket", "tickets"},
	// 商品 / 价格 / 贡献 / 评级 / 签到惩罚
	{"product", "products"}, {"product_stock", "products"}, {"price", "products"},
	{"contrib", "contrib"}, {"checkin_penal", "contrib"},
	// 签到惩罚是风控复核动作（解除），归 risk
	{"cross", "risk"},
}

// PermForRoute 路由 → 权限点（模块:read|write），返回空串表示无法推导（启动自检会拦）
//
// ro=true 的路由推导为 :read，其余为 :write。这是唯一的路由→权限点映射，
// adminRoute.perm 显式标注优先于本函数（见 s7-admincheck 的 permCode）。
func PermForRoute(route string, ro bool) string {
	if route == "" {
		return ""
	}
	module := permModuleForRoute(route)
	if module == "" {
		return ""
	}
	// 模块必须真实存在于权限点白名单：路由名以 http 开头的会匹配到
	// "http" 这个 Group() 关键字（实际路由是 http_allow_ip 等，归入别的
	// 模块组或设置），拼出 "http:write" 这种不在白名单的权限点——
	// 运行时永远不会命中（角色无法授予），等于给管理员一个必然 403 的死路由。
	// 返回空串让启动自检 panic，强制在 adminRoute.perm 显式标注。
	action := "write"
	if ro {
		action = "read"
	}
	code := module + ":" + action
	if !AdminPermCodeValid(code) {
		return ""
	}
	return code
}

// permModuleForRoute 路由名按最长前缀归到模块
func permModuleForRoute(route string) string {
	best := ""
	mod := ""
	for _, g := range permRouteGroups {
		if strings.HasPrefix(route, g.Prefix) && len(g.Prefix) > len(best) {
			best, mod = g.Prefix, g.Module
		}
	}
	// 少量「名字不以模块组开头」的独立路由显式兜底（表里 ro 路由的缺省）
	if mod == "" {
		switch route {
		case "logs", "logs_session", "log_payload", "logs_purge", "table_stats":
			mod = "audit"
		case "dashboard":
			mod = "dispatch"
		case "menu_layout", "menu_layout_set":
			mod = "settings" // 后台菜单布局属个人偏好设置
		case "accounts_bindings_list":
			mod = "models" // 上游账号绑定模型列表（模型域）
		}
	}
	if mod == "" {
		return ""
	}
	return mod
}

// AdminHasPerm 管理员是否拥有某权限点（服务端唯一判定入口）
//
// role_id NULL 视为超管；含 '*' 或精确匹配放行；空 perm、缺行、DB 错误拒绝优先。
func (a *App) AdminHasPerm(adminID int, perm string) bool {
	if adminID <= 0 || perm == "" {
		return false
	}
	row, err := a.DB.QueryRow("SELECT role_id FROM admins WHERE id = ? LIMIT 1", adminID)
	if err == mydb.ErrNoRows {
		return false
	}
	if err != nil {
		return false
	}
	// role_id NULL → 超管；非 NULL 走角色权限点
	if v, ok := row["role_id"]; !ok || v == nil {
		return true
	}
	roleID := intOf(row, "role_id")
	if roleID <= 0 {
		return true
	}
	perms, err := a.AdminRolePerms(roleID)
	if err != nil {
		return false
	}
	for _, p := range perms {
		if p == AdminPermAll || p == perm {
			return true
		}
	}
	return false
}

// AdminRolePerms 读角色权限点集合（* 表示超管通配）
func (a *App) AdminRolePerms(roleID int) ([]string, error) {
	rows, err := a.DB.Query("SELECT perm FROM admin_role_permissions WHERE role_id = ?", roleID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		p := strings.TrimSpace(strOf(r, "perm"))
		if p != "" {
			out = append(out, p)
		}
	}
	return out, nil
}

// AdminRole 角色行（列表/详情用）
type AdminRole struct {
	ID         int      `json:"id"`
	Name       string   `json:"name"`
	Code       string   `json:"code"`
	Remark     string   `json:"remark"`
	IsSystem   bool     `json:"is_system"`
	Perms      []string `json:"perms"`
	AdminCount int      `json:"admin_count"`
}

// AdminRoleList 角色列表（含权限点与绑定人数，超管可调）
func (a *App) AdminRoleList() ([]AdminRole, error) {
	rows, err := a.DB.Query("SELECT id, name, code, remark, is_system FROM admin_roles ORDER BY id")
	if err != nil {
		return nil, err
	}
	permRows, perr := a.DB.Query("SELECT role_id, perm FROM admin_role_permissions ORDER BY role_id, perm")
	if perr != nil {
		return nil, perr
	}
	permByRole := make(map[int][]string)
	for _, p := range permRows {
		rid := intOf(p, "role_id")
		permByRole[rid] = append(permByRole[rid], strOf(p, "perm"))
	}
	countRows, cerr := a.DB.Query("SELECT role_id, COUNT(*) AS n FROM admins WHERE role_id IS NOT NULL GROUP BY role_id")
	if cerr != nil {
		return nil, cerr
	}
	countByRole := make(map[int]int)
	for _, c := range countRows {
		countByRole[intOf(c, "role_id")] = intOf(c, "n")
	}
	out := make([]AdminRole, 0, len(rows))
	for _, r := range rows {
		id := intOf(r, "id")
		perms := permByRole[id]
		if perms == nil {
			perms = []string{}
		}
		out = append(out, AdminRole{
			ID: id, Name: strOf(r, "name"), Code: strOf(r, "code"),
			Remark: strOf(r, "remark"), IsSystem: intOf(r, "is_system") == 1,
			Perms: perms, AdminCount: countByRole[id],
		})
	}
	return out, nil
}

// normalizePermList 权限点列表清洗：去空白、去重、白名单校验；'*' 只允许
// 出现在系统内置 super_admin 上（普通角色不允许自行授予通配，避免提权链）。
func normalizePermList(in []string, allowStar bool) ([]string, error) {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if p == AdminPermAll {
			if !allowStar {
				return nil, fmt.Errorf("权限点 %q 仅超级管理员角色可用", p)
			}
			return []string{AdminPermAll}, nil
		}
		if !AdminPermCodeValid(p) {
			return nil, fmt.Errorf("未知权限点: %s", p)
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out, nil
}

// AdminRoleCreate 新建角色（仅超管可调；code 唯一；权限点必须过白名单）
func (a *App) AdminRoleCreate(name, code, remark string, perms []string) (int, error) {
	name = strings.TrimSpace(name)
	code = strings.TrimSpace(code)
	if name == "" || code == "" {
		return 0, fmt.Errorf("角色名与 code 不能为空")
	}
	if len(code) > 50 {
		return 0, fmt.Errorf("角色 code 过长")
	}
	if code == RoleSuperAdmin {
		return 0, fmt.Errorf("super_admin 为系统内置角色，不可新建/覆盖")
	}
	clean, err := normalizePermList(perms, false)
	if err != nil {
		return 0, err
	}
	var id int64
	terr := a.DB.Tx(func(tx *mydb.Tx) error {
		_, existErr := tx.QueryRow("SELECT id FROM admin_roles WHERE code = ? LIMIT 1", code)
		if existErr == nil {
			return fmt.Errorf("角色 code 已存在: %s", code)
		}
		if existErr != mydb.ErrNoRows {
			return existErr
		}
		_, newID, eerr := tx.Exec(
			"INSERT INTO admin_roles (name, code, remark, is_system) VALUES (?, ?, ?, 0)",
			name, code, strings.TrimSpace(remark))
		if eerr != nil {
			return eerr
		}
		id = newID
		for _, p := range clean {
			if _, _, perr := tx.Exec(
				"INSERT INTO admin_role_permissions (role_id, perm) VALUES (?, ?)", newID, p); perr != nil {
				return perr
			}
		}
		return nil
	})
	if terr != nil {
		return 0, terr
	}
	return int(id), nil
}

// AdminRoleUpdate 编辑角色名/备注/权限点（系统角色不可降级权限点；super_admin 不可改）
func (a *App) AdminRoleUpdate(roleID int, name, remark string, perms []string) error {
	if roleID <= 0 {
		return fmt.Errorf("无效的角色 id")
	}
	row, err := a.DB.QueryRow("SELECT id, code, is_system FROM admin_roles WHERE id = ? LIMIT 1", roleID)
	if err == mydb.ErrNoRows {
		return fmt.Errorf("角色不存在")
	}
	if err != nil {
		return err
	}
	code := strOf(row, "code")
	if code == RoleSuperAdmin || intOf(row, "is_system") == 1 && code == RoleSuperAdmin {
		return fmt.Errorf("super_admin 为系统内置角色，不可修改")
	}
	allowStar := false
	clean, cerr := normalizePermList(perms, allowStar)
	if cerr != nil {
		return cerr
	}
	_ = name
	_ = remark
	return a.DB.Tx(func(tx *mydb.Tx) error {
		if strings.TrimSpace(name) != "" {
			if _, _, e := tx.Exec("UPDATE admin_roles SET name = ? WHERE id = ?", strings.TrimSpace(name), roleID); e != nil {
				return e
			}
		}
		if _, _, e := tx.Exec("UPDATE admin_roles SET remark = ? WHERE id = ?", strings.TrimSpace(remark), roleID); e != nil {
			return e
		}
		if _, _, e := tx.Exec("DELETE FROM admin_role_permissions WHERE role_id = ?", roleID); e != nil {
			return e
		}
		for _, p := range clean {
			if _, _, e := tx.Exec("INSERT INTO admin_role_permissions (role_id, perm) VALUES (?, ?)", roleID, p); e != nil {
				return e
			}
		}
		return nil
	})
}

// AdminRoleDelete 删除角色（系统内置不可删；被管理员引用时拒绝）
func (a *App) AdminRoleDelete(roleID int) error {
	if roleID <= 0 {
		return fmt.Errorf("无效的角色 id")
	}
	row, err := a.DB.QueryRow("SELECT code, is_system FROM admin_roles WHERE id = ? LIMIT 1", roleID)
	if err == mydb.ErrNoRows {
		return fmt.Errorf("角色不存在")
	}
	if err != nil {
		return err
	}
	if strOf(row, "code") == RoleSuperAdmin {
		return fmt.Errorf("super_admin 为系统内置角色，不可删除")
	}
	if intOf(row, "is_system") == 1 {
		return fmt.Errorf("系统内置角色不可删除")
	}
	used, cerr := a.DB.QueryRow("SELECT COUNT(*) AS n FROM admins WHERE role_id = ?", roleID)
	if cerr != nil {
		return cerr
	}
	if intOf(used, "n") > 0 {
		return fmt.Errorf("仍有 %d 名管理员绑定该角色，请先调整后再删", intOf(used, "n"))
	}
	return a.DB.Tx(func(tx *mydb.Tx) error {
		if _, _, e := tx.Exec("DELETE FROM admin_role_permissions WHERE role_id = ?", roleID); e != nil {
			return e
		}
		_, _, e := tx.Exec("DELETE FROM admin_roles WHERE id = ?", roleID)
		return e
	})
}

// AdminAssignRole 给管理员分配角色（roleID=0 表示恢复 NULL 超管；仅超管可调）
//
// 不允许把最后一个超管降级：查询 role_id IS NULL 或 super_admin 的管理员数，
// 若只剩 1 个且目标就是该管理员 → 拒绝。避免后台失去唯一的超管入口。
func (a *App) AdminAssignRole(adminID, roleID int) error {
	if adminID <= 0 {
		return fmt.Errorf("无效的管理员 id")
	}
	if roleID < 0 {
		return fmt.Errorf("无效的角色 id")
	}
	if roleID > 0 {
		row, err := a.DB.QueryRow("SELECT id FROM admin_roles WHERE id = ? LIMIT 1", roleID)
		if err == mydb.ErrNoRows {
			return fmt.Errorf("角色不存在")
		}
		if err != nil {
			return err
		}
		_ = row
	}
	if roleID > 0 {
		// 若目标不是超管，检查是否会把最后一个超管降掉
		roleRow, rerr := a.DB.QueryRow("SELECT code FROM admin_roles WHERE id = ? LIMIT 1", roleID)
		if rerr != nil {
			return rerr
		}
		if strOf(roleRow, "code") != RoleSuperAdmin {
			// 目标管理员当前是超管（role_id 为 NULL 或 super_admin 角色）且是最后一个超管 → 拒绝
			cur, cerr := a.DB.QueryRow("SELECT role_id FROM admins WHERE id = ? LIMIT 1", adminID)
			if cerr != nil {
				return cerr
			}
			isSuper := intOf(cur, "role_id") == 0
			if !isSuper {
				rr, rerr2 := a.DB.QueryRow("SELECT code FROM admin_roles WHERE id = ? LIMIT 1", intOf(cur, "role_id"))
				if rerr2 != nil {
					return rerr2
				}
				isSuper = strOf(rr, "code") == RoleSuperAdmin
			}
			if isSuper {
				cntRow, cerr2 := a.DB.QueryRow(
					"SELECT COUNT(*) AS n FROM admins a LEFT JOIN admin_roles r ON r.id = a.role_id "+
						"WHERE a.role_id IS NULL OR r.code = ?", RoleSuperAdmin)
				if cerr2 != nil {
					return cerr2
				}
				if intOf(cntRow, "n") <= 1 {
					return fmt.Errorf("不能降级最后一个超管管理员")
				}
			}
		}
	}
	return a.assignRoleExec(adminID, roleID)
}

// assignRoleExec 真正写 admins.role_id
func (a *App) assignRoleExec(adminID, roleID int) error {
	if roleID == 0 {
		_, _, err := a.DB.Exec("UPDATE admins SET role_id = NULL WHERE id = ?", adminID)
		return err
	}
	_, _, err := a.DB.Exec("UPDATE admins SET role_id = ? WHERE id = ?", roleID, adminID)
	return err
}
