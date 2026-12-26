// 阶段 7 T7.3：后台角色与权限点管理接口（仅超管可调，路由见 adminapi_handlers.go）。
// 路由层已标 admin:manage，此处再判一次（纵深防御）；写路由审计由 auditAdminWrite 挂载。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

// adminRoleManage 仅超管：拥有 '*' 通配或显式 admin:manage
func (s *Server) adminRoleManage(sess *session) bool {
	if s == nil || s.App == nil || sess == nil || sess.UID <= 0 {
		return false
	}
	return s.App.AdminHasPerm(sess.UID, app.AdminPermAll) ||
		s.App.AdminHasPerm(sess.UID, "admin:manage")
}

// adminRBAC 角色管理统一入口（按 route 分发）
func (s *Server) adminRBAC(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	// 纵深防御：非超管一律 403（且不区分路由，避免枚举）
	if !s.adminRoleManage(sess) {
		apiErr(w, adminPermDeniedMsg, http.StatusForbidden)
		return
	}
	switch route {
	case "admin_role_list":
		s.adminRoleList(w)
	case "admin_perm_list":
		s.adminPermList(w)
	case "admin_role_create":
		s.adminRoleCreate(w, r, sess)
	case "admin_role_update":
		s.adminRoleUpdate(w, r, sess)
	case "admin_role_delete":
		s.adminRoleDelete(w, r, sess)
	case "admin_admin_list":
		s.adminAdminList(w)
	case "admin_role_assign":
		s.adminRoleAssign(w, r, sess)
	default:
		apiErr(w, "未知接口: "+route, http.StatusNotFound)
	}
}

// adminRoleList 角色列表
func (s *Server) adminRoleList(w http.ResponseWriter) {
	list, err := s.App.AdminRoleList()
	if err != nil {
		apiErr(w, "读取角色失败", http.StatusInternalServerError)
		return
	}
	apiOK(w, map[string]any{"roles": list})
}

// adminPermList 权限点白名单（角色编辑界面勾选用）
func (s *Server) adminPermList(w http.ResponseWriter) {
	items := make([]map[string]any, 0, len(app.AdminPermissionCodes))
	for _, p := range app.AdminPermissionCodes {
		items = append(items, map[string]any{"code": p.Code, "label": p.Label})
	}
	// code 形如 "模块:动作"，前端按冒号前段自行分组；all 是超管通配标记
	apiOK(w, map[string]any{"perms": items, "all": app.AdminPermAll})
}

// adminRoleCreate 新建角色
func (s *Server) adminRoleCreate(w http.ResponseWriter, r *http.Request, _ *session) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体格式错误", http.StatusBadRequest)
		return
	}
	id, cerr := s.App.AdminRoleCreate(strOf(body, "name"), strOf(body, "code"),
		strOf(body, "remark"), permListFromBody(body))
	if cerr != nil {
		apiErr(w, cerr.Error(), http.StatusBadRequest)
		return
	}
	apiOK(w, map[string]any{"id": id})
}

// adminRoleUpdate 编辑角色
func (s *Server) adminRoleUpdate(w http.ResponseWriter, r *http.Request, _ *session) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体格式错误", http.StatusBadRequest)
		return
	}
	roleID := appInt(body, "id")
	if roleID <= 0 {
		roleID = appInt(body, "role_id")
	}
	if err := s.App.AdminRoleUpdate(roleID, strOf(body, "name"),
		strOf(body, "remark"), permListFromBody(body)); err != nil {
		apiErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	apiOK(w, map[string]any{"id": roleID})
}

// adminRoleDelete 删除角色（系统内置与仍被绑定的角色拒绝）
//
// id 取值：优先 query（GET 风格/链接式调用），其次 JSON body（与其它写接口一致）。
func (s *Server) adminRoleDelete(w http.ResponseWriter, r *http.Request, _ *session) {
	roleID := queryInt(r, "id")
	if roleID <= 0 {
		if body, err := decodeJSONBody(r); err == nil {
			roleID = appInt(body, "id")
			if roleID <= 0 {
				roleID = appInt(body, "role_id")
			}
		}
	}
	if roleID <= 0 {
		apiErr(w, "无效的角色 id", http.StatusBadRequest)
		return
	}
	if err := s.App.AdminRoleDelete(roleID); err != nil {
		apiErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	apiOK(w, map[string]any{"id": roleID})
}

// adminAdminList 管理员列表（分配角色界面：id/username/role_id/role_code/enabled）
func (s *Server) adminAdminList(w http.ResponseWriter) {
	rows, err := s.App.DB.Query(
		"SELECT a.id, a.username, a.enabled, a.role_id, r.code AS role_code " +
			"FROM admins a LEFT JOIN admin_roles r ON r.id = a.role_id ORDER BY a.id")
	if err != nil {
		apiErr(w, "读取管理员失败", http.StatusInternalServerError)
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		rid := appInt(row, "role_id")
		items = append(items, map[string]any{
			"id": appInt(row, "id"), "username": strOf(row, "username"),
			"enabled": appInt(row, "enabled") == 1,
			"role_id": rid, "role_code": strOf(row, "role_code"),
			// role_id 为 NULL 的存量管理员视为超管（与 AdminHasPerm 同口径）
			"is_super": rid == 0 || strOf(row, "role_code") == app.RoleSuperAdmin,
		})
	}
	apiOK(w, map[string]any{"admins": items})
}

// adminRoleAssign 给管理员分配角色（role_id=0 恢复 NULL 超管；最后一个超管不可降级）
func (s *Server) adminRoleAssign(w http.ResponseWriter, r *http.Request, _ *session) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体格式错误", http.StatusBadRequest)
		return
	}
	adminID := appInt(body, "admin_id")
	if adminID <= 0 {
		adminID = appInt(body, "id")
	}
	if adminID <= 0 {
		apiErr(w, "无效的管理员 id", http.StatusBadRequest)
		return
	}
	roleID := appInt(body, "role_id")
	if err := s.App.AdminAssignRole(adminID, roleID); err != nil {
		apiErr(w, err.Error(), http.StatusBadRequest)
		return
	}
	apiOK(w, map[string]any{"admin_id": adminID, "role_id": roleID})
}

// permListFromBody 兼容 perms 数组（[]any / []string）或 perm 单个字符串
func permListFromBody(body map[string]any) []string {
	var raw []any
	if v, ok := body["perms"]; ok {
		switch t := v.(type) {
		case []any:
			raw = t
		case []string:
			out := make([]string, 0, len(t))
			for _, s := range t {
				out = append(out, s)
			}
		case string:
			raw = []any{t}
		}
	} else if p := strOf(body, "perm"); p != "" {
		raw = []any{p}
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if p, ok := v.(string); ok {
			out = append(out, p)
		}
	}
	return out
}

// queryInt 取 query 整数参数（解析失败返回 0）
func queryInt(r *http.Request, key string) int {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if v == "" {
		return 0
	}
	n := 0
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return 0
		}
		n = n*10 + int(v[i]-'0')
		if n > 1<<30 {
			return 0
		}
	}
	return n
}
