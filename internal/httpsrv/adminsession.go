// 管理端会话有效性校验（2026-12-07 全仓安全审查修复）。
//
// 修复的两处结构性缺口，同一条根因：管理端只判「这个会话 id 在内存表里存在」，
// 从不判「这个会话属于谁」。
//
//  1. route=csrf 是公开路由（adminapi_handlers.go 的 pub:true），会给匿名请求者
//     建一个 UID=0、kind=admin 的会话并下发 APIGWADMIN_GO。只判存在 ⇒
//     匿名两步即管理员全权限：GET ?route=csrf 取 token 与 Cookie，再带
//     X-CSRF-Token 调任意 route（GET 甚至不需要 token，见 checkCSRF）。
//
//  2. 管理端会话从不回查 admins 表：管理员被停用或删除后，旧 Cookie 仍全权有效
//     直到进程重启。用户端相反——userapi.go 每个请求都回查 users.enabled，
//     两端口径不一致本身就是缺陷。
//
// 因此管理端鉴权 = 会话存在 + 会话属于管理员 + 该管理员仍启用。
// 判据必须放在 handleAdminAPI 的鉴权分支里（而非各个 handler），
// 因为新增 route 只会登记到表里，不会记得自己补一次身份校验。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/mydb"
)

// adminAlive 判断该会话背后是否仍是一个有效管理员。
//
// uid<=0 是登录页的匿名 CSRF 会话（adminCSRFHandler 建的），不是登录态；
// kind 必须为 admin，否则把用户端会话 id 抄进管理端 Cookie 就能越权
// （Kind 此前只写不读，见 session.go 的类型定义）。
func (s *Server) adminAlive(r *http.Request, sess *session) bool {
	if sess == nil || sess.UID <= 0 || sess.Kind != "admin" {
		return false
	}
	row, err := s.App.DB.QueryRow(
		"SELECT enabled FROM admins WHERE id = ? LIMIT 1", sess.UID)
	if err == mydb.ErrNoRows {
		// 管理员已被删除：会话立即失效
		return false
	}
	if err != nil {
		// 数据库不可用：拒绝而不是放行。与用户端 UserByID 失败即 401 同口径。
		logErr("admin_api", r, "校验管理员会话失败（数据库不可用）", err)
		return false
	}
	return appInt(row, "enabled") == 1
}
