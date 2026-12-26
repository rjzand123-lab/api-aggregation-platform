// 管理端 route → 处理器映射（**唯一权威登记**）。
// 详细决策记录已移入知识库与提交说明。
package httpsrv

import (
	"net/http"
)

// adminRouteHandler 管理端统一处理器签名
//
// 与用户端同样的 type alias 技巧：method expression 可直接赋值。
type adminRouteHandler = func(s *Server, w http.ResponseWriter, r *http.Request,
	route string, sess *session)

// adminRoute 一条管理端路由的登记
type adminRoute struct {
	// h 处理器（必需）。nil 会被启动期自检拦下。
	h adminRouteHandler
	// ro 只读：允许 GET/HEAD。
	ro bool
	// pub 免登录：在鉴权与 CSRF 之前分发。
	pub bool
	// perm 显式权限点（如 "keys:write"）。空则按 ro / 路由名推导，
	// 由 app.PermForRoute 给出（权限点白名单的唯一定义源）。
	perm                string
	module, audit       string
	sensitive, critical bool
}

// permCode 本条路由生效的权限点（显式 perm 优先、按 ro/路由名推导兜底）。
// 返回空串表示既未标注也推不出来，启动自检必须 panic（见 assertAdminPerms）。
func (e adminRoute) permCode(route string) string {
	return adminPermForRoute(route, e)
}
