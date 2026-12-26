// 管理端路由权限校验（阶段 7 T7.2）。
//
// 权限点白名单与角色判定归 app 层（internal/app/rbac.go，由 s7-rbac 提供）：
// 这里只负责「路由 → 权限点」的取值、启动自检与请求期判定，不重复实现权限集合。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
)

// adminPermForRoute 本条路由生效的权限点
//
// 显式 perm 标注优先；未标注的按 ro 与路由名推导（curl 关口见 app.PermForRoute）。
// 空串表示既没标注也推不出——启动自检应已 panic，这里仍返回空串交由
// adminHasPerm 拒绝（fail closed，绝不把空权限当放行）。
func adminPermForRoute(route string, e adminRoute) string {
	if e.perm != "" {
		return e.perm
	}
	return app.PermForRoute(route, e.ro)
}

// assertAdminPerms 管理端路由表权限标注启动自检（fail fast）。
//
// 每条路由都必须能得出非空权限点（显式标注或按 ro/路由名推导）；
// 漏标注会让该路由在运行期因「推不出权限点」被误判 403，后台功能静默失效，
// 所以必须在启动期就拦住，而不是等管理员点不开页面才发现。
func assertAdminPerms() {
	for route, e := range adminHandlers {
		if e.pub {
			continue // 公开路由在鉴权之前分发，不参与权限判定
		}
		if code := e.permCode(route); code == "" {
			panic("adminHandlers: route " + route + " 没有可推导的权限点（请在 adminRoute.perm 显式标注）")
		}
	}
}

// adminHasPerm 管理员是否拥有该路由所需权限点。
//
// 判定委托 app.AdminHasPerm（超管 / 通配 '*' / 角色权限点由 app 层统一处理）。
// 当前管理员身份取自治会话 UID；空权限点按「无权限」处理，不做放行。
func (s *Server) adminHasPerm(sess *session, e adminRoute, route string) bool {
	// 自身会话路由不走角色权限点：退出 / 看自己是谁 / 改自己的密码，任何
	// 已登录管理员都该能用（否则只读角色连退出都 403，失去改密入口）。
	// 这里放行的是「已通过 currentSession + adminAlive 的管理员」，不是匿名。
	if adminSelfServedRoute(route) {
		return true
	}
	if s == nil || s.App == nil || sess == nil {
		return false
	}
	code := e.permCode(route)
	if code == "" {
		return false
	}
	return s.App.AdminHasPerm(sess.UID, code)
}

// adminSelfServedRoutes 不走 RBAC 的自身会话路由（只操作调用者自己的会话/密码）
//
// 放行「任何已登录管理员」而不是「任何请求」：它们仍在 currentSession +
// adminAlive 之后才到达这里（匿名请求在 adminapi.go 已经 401 返回）。
var adminSelfServedRoutes = map[string]bool{
	"logout":            true,
	"me":                true,
	"admin_pass_change": true,
}

// adminSelfServedRoute 是否自身会话路由
func adminSelfServedRoute(route string) bool {
	return adminSelfServedRoutes[route]
}

// requireAdminPerm 管理端权限校验：无权限回 403。
//
// 位置在会话 + adminAlive 之后、CSRF 校验之前；403 仅对「已登录管理员」出现，
// 未知路由仍是 404，不泄露路由是否存在。
func (s *Server) requireAdminPerm(w http.ResponseWriter, sess *session, e adminRoute, route string) bool {
	if s.adminHasPerm(sess, e, route) {
		return true
	}
	apiErr(w, adminPermDeniedMsg, http.StatusForbidden)
	return false
}

// adminPermDeniedMsg 无权限的统一文案（不透露所需权限点，避免被枚举）
const adminPermDeniedMsg = "无权限"
