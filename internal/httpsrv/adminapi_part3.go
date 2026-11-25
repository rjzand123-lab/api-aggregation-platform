// 本文件由 adminapi.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"net/http"
	"strings"
)

// adminLogin 管理员登录（admins 表为唯一认证来源，密码 Argon2id）
func (s *Server) adminLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, "仅支持 POST", 405)
		return
	}
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	username := strings.TrimSpace(strOf(body, "username"))
	pass := strOf(body, "password")
	ip := clientIP(r)
	if s.throttleLocked("admin", ip) {
		apiErr(w, "尝试过于频繁，请 15 分钟后再试", 429)
		return
	}
	row, okAuth, authErr := s.verifyAdminCredential(r, username, pass)
	if authErr != nil {
		// 数据库故障必须与「密码错」区分开。
		// 曾经把两者都回 401「用户名或密码错误」，结果一次「服务连错了库」
		// 被伪装成密码错误，排查绕了很久。而且此时不该计失败次数——
		// 数据库挂掉会把所有管理员锁死在限速里。
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	if !okAuth {
		s.throttleFail("admin", ip)
		apiErr(w, "用户名或密码错误", 401)
		return
	}
	s.throttleClear("admin", ip)

	// 懒迁移：旧 bcrypt 登录成功后升级为 Argon2id
	if !strings.HasPrefix(strOf(row, "pass_hash"), "$argon2id$") {
		if h, herr := HashPassword(pass); herr == nil {
			s.App.DB.Exec("UPDATE admins SET pass_hash = ? WHERE id = ?", h, appInt(row, "id"))
		}
	}

	_, id := s.sess.create(appInt(row, "id"), strOf(row, "username"), "admin")
	setSessionCookie(w, r, "admin", id)
	apiOK(w, map[string]any{"admin": map[string]any{
		"id": appInt(row, "id"), "username": strOf(row, "username"),
	}})
}
