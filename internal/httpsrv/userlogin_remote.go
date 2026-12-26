// 远端认证成功后的本地用户映射与登录收尾（普通 /api/user?route=login）。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
)

// finishRemoteUserLogin 把远端通过的账号映射到本地 users，再复用本地登录收尾。
// 远端返回的 email 是唯一稳定标识；本地已有账号不覆盖密码哈希与等级权限。
func (s *Server) finishRemoteUserLogin(w http.ResponseWriter, r *http.Request, res app.RemoteAuthResult, login, password, ip, userKey string) {
	row, err := s.resolveRemoteLocalUser(w, r, res, login, password)
	if err != nil {
		logErr("user_login", r, "远端账号映射本地用户失败", err)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	if row == nil {
		return
	}
	if appInt(row, "enabled") != 1 || appInt(row, "status") == 2 || appInt(row, "status") == 0 {
		s.recordLoginAttempt(r, "user", appInt(row, "id"), strOf(row, "username"), false, "disabled")
		apiErr(w, "账户已被禁用", 403)
		return
	}
	s.syncRemotePasswordToLocal(row, password)
	s.throttleClear("user", ip)
	s.throttleClear("user_usr", userKey)
	uid := appInt(row, "id")
	uname := strOf(row, "username")
	s.App.RecordLoginIP(uid, ip)
	s.recordLoginAttempt(r, "user", uid, uname, true, "")
	_, id := s.sess.create(uid, uname, "user")
	if id == "" {
		apiErr(w, "会话服务暂不可用", 503)
		return
	}
	setSessionCookie(w, r, "user", id)
	apiOK(w, map[string]any{"user": map[string]any{
		"id": uid, "username": uname, "level": appInt(row, "level"),
	}})
}

// resolveRemoteLocalUser 按远端 email（优先）和登录名找本地账号；都不存在时创建本地兜底行。
// 创建失败或邮箱冲突时已写响应并返回 nil。
func (s *Server) resolveRemoteLocalUser(w http.ResponseWriter, r *http.Request, res app.RemoteAuthResult, login, password string) (map[string]any, error) {
	// 只映射本站已验证邮箱的账号：用户自助绑定邮箱只写 verified=0，
	// 直接按未验证邮箱对接远端身份会让该邮箱的远端持有者接管本地余额/密钥。
	email := strings.ToLower(strings.TrimSpace(res.User.Email))
	if email != "" {
		row, qerr := s.App.DB.QueryRow("SELECT * FROM users WHERE LOWER(email) = ? AND email_verified = 1 LIMIT 1", email)
		if qerr == nil {
			return row, nil
		}
		if qerr != mydb.ErrNoRows {
			return nil, qerr
		}
	}
	// 远端身份只以邮箱为准（远端表唯一键 app_id+email），不按用户名猜：
	// 否则远端同名用户可能被映射到本地另一个人的账号，拿到其权限与余额。
	username := remoteLocalUsername(email, login)
	hash, herr := HashPassword(password)
	if herr != nil {
		return nil, herr
	}
	_, lastID, ierr := s.App.DB.Exec(
		"INSERT INTO users (username, pass_hash, level, enabled, email, email_verified, status) VALUES (?,?,0,1,?,1,1)",
		username, hash, nullableEmail(email))
	if ierr == nil {
		return s.App.DB.QueryRow("SELECT * FROM users WHERE id = ? LIMIT 1", int(lastID))
	}
	if !isDupKeyError(ierr) {
		return nil, ierr
	}
	// 并发建号撞唯一键：优先按邮箱取回刚建好的行；否则用唯一用户名再建一次。
	if email != "" {
		if row, qerr := s.App.DB.QueryRow("SELECT * FROM users WHERE LOWER(email) = ? AND email_verified = 1 LIMIT 1", email); qerr == nil {
			return row, nil
		}
	}
	username = remoteUniqueLocalUsername(username, res.User.UserID)
	_, lastID, ierr = s.App.DB.Exec(
		"INSERT INTO users (username, pass_hash, level, enabled, email, email_verified, status) VALUES (?,?,0,1,?,1,1)",
		username, hash, nullableEmail(email))
	if ierr != nil {
		if isDupKeyError(ierr) {
			apiErr(w, "账号映射冲突，请联系管理员", 409)
			return nil, nil
		}
		return nil, ierr
	}
	return s.App.DB.QueryRow("SELECT * FROM users WHERE id = ? LIMIT 1", int(lastID))
}

// syncRemotePasswordToLocal 远端登录成功后，把本次校验通过的密码哈希写回本地已有账号。
func (s *Server) syncRemotePasswordToLocal(row map[string]any, password string) {
	uid := appInt(row, "id")
	if uid <= 0 || password == "" {
		return
	}
	if ok, err := VerifyPassword(strOf(row, "pass_hash"), password); err == nil && ok {
		return
	}
	hash, err := HashPassword(password)
	if err != nil {
		return
	}
	if _, _, err := s.App.DB.Exec("UPDATE users SET pass_hash = ? WHERE id = ?", hash, uid); err != nil {
		return
	}
	s.App.RevokeUserAuthTokens(uid)
	s.sess.delByUID(uid, "user", "")
}

// remoteLocalUsername 远端成功但本地无账号时，用邮箱前缀或登录名生成可显示的本地用户名。
func remoteLocalUsername(email, login string) string {
	base := ""
	if email != "" {
		if i := strings.IndexByte(email, '@'); i > 0 {
			base = email[:i]
		}
	}
	if base == "" {
		base = strings.TrimSpace(login)
	}
	if base == "" {
		base = "remote_user"
	}
	return app.TruncRunes(base, 40)
}

// remoteUniqueLocalUsername 在基础用户名上追加远端用户号，避开并发同名。
func remoteUniqueLocalUsername(base string, remoteID int64) string {
	suffix := "_remote"
	if remoteID > 0 {
		suffix = "_r" + app.Itoa64(remoteID)
	}
	return app.TruncRunes(base, 50-len([]rune(suffix))) + suffix
}

// nullableEmail 空邮箱存 NULL，避免多个本地兜底账号撞唯一邮箱索引。
func nullableEmail(email string) any {
	if email == "" {
		return nil
	}
	return email
}
