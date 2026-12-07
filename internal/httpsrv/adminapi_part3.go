// 本文件由 adminapi.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"net/http"
	"strings"
)

// adminLogin 管理员登录（admins 表为唯一认证来源，密码 Argon2id）。
func (s *Server) adminLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, "仅支持 POST", 405)
		return
	}
	// 匿名入口用固定小上限（64KB）：超限回 413，不把驱动/IO 原文回给前端
	body, ok := decodeAnonymousBody(w, r)
	if !ok {
		return
	}
	username := strings.TrimSpace(strOf(body, "username"))
	pass := strOf(body, "password")
	ip := clientIP(r)
	if !s.adminLoginGate(w, r, ip, username) {
		return
	}
	row, okAuth, authErr := s.verifyAdminCredential(r, username, pass)
	if authErr != nil {
		// 数据库故障必须与「密码错」区分开，且不计失败次数——数据库挂掉会把
		// 所有管理员锁死在限速里。
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	if !okAuth {
		s.adminLoginFail(ip, username)
		apiErr(w, "用户名或密码错误", 401)
		return
	}
	s.adminLoginClear(ip, username)
	s.issueAdminSession(w, r, row, pass)
}

// adminLoginGate 登录前置校验：CSRF 与二维限速。通过返回 true，否则已写好响应返回 false。
//
// CSRF（登录 CSRF 修复，2026-12-07）：login 是 pub 路由，不走 handleAdminAPI 的
// checkCSRF，因此必须在 handler 内显式校验。前端登录页先用 GET ?route=csrf 取
// token 与匿名会话 Cookie（adminCSRFHandler），再带 X-CSRF-Token 提交本请求。
// 拿不到 token / 会话（或 token 不匹配）→ 明确 403，绝不静默放行
// （旧实现直接跳过，第三方页面可诱导受害者以攻击者账号登录）。
func (s *Server) adminLoginGate(w http.ResponseWriter, r *http.Request, ip, username string) bool {
	loginSess, _, hasSess := s.currentSession(r, "admin")
	if !hasSess || !checkCSRF(r, loginSess) {
		apiErr(w, "CSRF 校验失败，请刷新页面重试", 403)
		return false
	}
	// 二维限速：IP 与账号任一维度超限即拒（见 adminloginguard.go）。
	if s.adminLoginLocked(ip, username) {
		apiErr(w, "尝试过于频繁，请 15 分钟后再试", 429)
		return false
	}
	return true
}

// issueAdminSession 登录成功后签发管理端会话：旧 bcrypt 懒迁移为 Argon2id、
// 建会话、写 Cookie、清掉登录前的匿名会话、回写身份。
func (s *Server) issueAdminSession(w http.ResponseWriter, r *http.Request, row map[string]any, pass string) {
	// 懒迁移：旧 bcrypt 登录成功后升级为 Argon2id
	if !strings.HasPrefix(strOf(row, "pass_hash"), "$argon2id$") {
		if h, herr := HashPassword(pass); herr == nil {
			s.App.DB.Exec("UPDATE admins SET pass_hash = ? WHERE id = ?", h, appInt(row, "id"))
		}
	}
	_, id := s.sess.create(appInt(row, "id"), strOf(row, "username"), "admin")
	setSessionCookie(w, r, "admin", id)
	// 登录成功后清掉登录前那条匿名（UID=0）/旧会话：adminAlive 已拒绝 UID<=0 的
	// 会话，但它会一直占内存到 24h GC，主动清理更干净。
	if oldID := sessionID(r, "admin"); oldID != "" && oldID != id {
		s.sess.del(oldID)
	}
	apiOK(w, map[string]any{"admin": map[string]any{
		"id": appInt(row, "id"), "username": strOf(row, "username"),
	}})
}
