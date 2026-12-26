// 本文件由 userapi.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

func (s *Server) userPublicRoute(w http.ResponseWriter, r *http.Request, route string) {
	switch route {
	case "login":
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
		passwordPlain := strOf(body, "password")

		// 登录失败限速（15 分钟窗口，≥5 次锁定）：IP 与账号双维度，
		// 任一达到阈值即拒绝，防止换 IP 对同一账号无限爆破
		ip := clientIP(r)
		userKey := strings.ToLower(strings.TrimSpace(username))
		if s.throttleLocked("user", ip) || s.throttleLocked("user_usr", userKey) {
			s.recordLoginAttempt(r, "user", 0, username, false, "locked")
			apiErr(w, "尝试过于频繁，请 15 分钟后再试", 429)
			return
		}
		// 远端认证模式：先走远端平台。远端明确禁用直接拒绝；远端账号不存在、
		// 平台不可用或被远端限流时回落本地账号——远端对「账号不存在」也会计失败，
		// 若按它的限流拒绝，几个存量本地账号正常登录就会把全站锁死。
		if s.App.UserAuthMode() == "remote" {
			res := s.App.RemoteAuthLogin(username, passwordPlain, ip)
			switch res.Kind {
			case app.RemoteAuthOK:
				s.finishRemoteUserLogin(w, r, res, username, passwordPlain, ip, userKey)
				return
			case app.RemoteAuthDisabled:
				s.recordLoginAttempt(r, "user", 0, username, false, "disabled")
				apiErr(w, "账户已被禁用", 403)
				return
			}
		}
		u, okAuth, authErr := s.verifyUserCredential(r, username, passwordPlain)
		if authErr != nil {
			// 与管理员登录同一原则：数据库故障 ≠ 密码错，不能回 401 掩盖故障
			s.recordLoginAttempt(r, "user", 0, username, false, "db_error")
			apiErr(w, "服务暂时不可用，请稍后重试", 500)
			return
		}
		if !okAuth {
			s.throttleFail("user", ip)
			s.throttleFail("user_usr", userKey)
			s.recordLoginAttempt(r, "user", appInt(u, "id"), username, false, "bad_cred")
			apiErr(w, "用户名或密码错误", 401)
			return
		}
		s.throttleClear("user", ip)
		s.throttleClear("user_usr", userKey)

		// 无邮箱或未验证邮箱的老账号：先补邮箱，验证码通过前不建会话。
		if strings.TrimSpace(strOf(u, "email")) == "" || appInt(u, "email_verified") != 1 {
			apiOK(w, map[string]any{"need_email_bind": true, "username": strOf(u, "username")})
			return
		}

		// 与管理员登录同一口径：旧 bcrypt 登录成功后升级为 Argon2id，
		// 已是最新算法的账号直接跳过，不做任何多余计算。
		s.UpgradePasswordIfNeeded("users", appInt(u, "id"), passwordPlain, strOf(u, "pass_hash"))

		// 登录来源留痕（2026-12-11）：滚动 prev ← last 再写本次。
		//
		// 放在**校验通过之后**：失败尝试不写，否则攻击者连错几次密码就能
		// 把「上一次登录 IP」冲成自己的地址，把真实痕迹盖掉。
		// 用与限速同一个 ip（clientIP(r)，不可伪造），不是读头拼出来的。
		s.App.RecordLoginIP(appInt(u, "id"), ip)
		s.recordLoginAttempt(r, "user", appInt(u, "id"), username, true, "")

		_, id := s.sess.create(appInt(u, "id"), strOf(u, "username"), "user")
		if id == "" {
			apiErr(w, "会话服务暂不可用", 503)
			return
		}
		setSessionCookie(w, r, "user", id)
		apiOK(w, map[string]any{"user": map[string]any{
			"id": appInt(u, "id"), "username": strOf(u, "username"), "level": appInt(u, "level"),
		}})

	case "email_bind_send":
		s.userEmailBindSend(w, r)

	case "email_bind_verify":
		s.userEmailBindVerify(w, r)

	case "register", "register_status":
		// 注册开关（settings.register_enabled，默认关闭）
		enabled := s.App.SettingGet("register_enabled", "0") == "1"
		if route == "register_status" {
			apiOK(w, map[string]any{"enabled": enabled})
			return
		}
		if !enabled {
			apiErr(w, "注册已关闭", 403)
			return
		}
		s.userRegister(w, r)

	case "register_send":
		if s.App.SettingGet("register_enabled", "0") != "1" {
			apiErr(w, "注册已关闭", 403)
			return
		}
		s.userRegisterSend(w, r)

	case "password_reset_send":
		s.userPasswordResetSend(w, r)

	case "password_reset_confirm":
		s.userPasswordResetConfirm(w, r)

	default:
		apiErr(w, "未知接口", 404)
	}
}
