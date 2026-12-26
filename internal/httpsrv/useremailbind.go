// 老账号首次登录补邮箱：向认证平台发送注册验证码，验证成功同时写入本地邮箱与密码。
package httpsrv

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
	"aiapigo/internal/redisclient"
)

const emailBindTicketTTL = 15 * 60

// emailBindTicket 发送验证码后暂存在 Redis 的待完成信息（不存明文密码）。
type emailBindTicket struct {
	UID             int    `json:"uid"`
	Username        string `json:"username"`
	Email           string `json:"email"`
	PassHash        string `json:"pass_hash"`
	OldHash         string `json:"old_hash"`
	PasswordChanged bool   `json:"password_changed"`
}

// emailBindTicketKey 票据键只存 token 的哈希，Redis 里拿不到可用票据原文。
func emailBindTicketKey(token string) string {
	return "email_bind:" + app.HashToken(strings.TrimSpace(token))
}

// emailBindPassword 决定最终明文密码：留空沿用登录密码，填写则按本地规则校验。
func emailBindPassword(loginPassword, newPassword string) (string, bool, string) {
	if newPassword == "" {
		return loginPassword, false, ""
	}
	if msg := app.RegisterValidatePassword(newPassword); msg != "" {
		return "", false, msg
	}
	return newPassword, true, ""
}

// emailBindPlatformMessage 把平台注册接口的文案翻成补邮箱场景能照做的提示。
func emailBindPlatformMessage(msg string) string {
	msg = strings.TrimSpace(msg)
	if app.RemoteAuthPasswordRejected(msg) {
		return "请设置新密码：" + msg
	}
	if strings.Contains(msg, "该邮箱已注册") {
		return "该邮箱已被认证平台使用，请更换邮箱或联系管理员"
	}
	return msg
}

// emailBindEmailInUse 该邮箱是否已被其他本地账号占用（忽略大小写，排除自己）。
func (s *Server) emailBindEmailInUse(email string, uid int) (bool, error) {
	_, err := s.App.DB.QueryRow("SELECT id FROM users WHERE LOWER(email) = ? AND id <> ? LIMIT 1", email, uid)
	if err == mydb.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// userEmailBindSend 登录后补邮箱第一步：校验原凭据，在平台注册并发送验证码。
func (s *Server) userEmailBindSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, "仅支持 POST", 405)
		return
	}
	body, ok := decodeAnonymousBody(w, r)
	if !ok {
		return
	}
	username := strings.TrimSpace(strOf(body, "username"))
	password := strOf(body, "password")
	ip := clientIP(r)
	userKey := strings.ToLower(username)
	if s.throttleLocked("user", ip) || s.throttleLocked("user_usr", userKey) {
		s.recordLoginAttempt(r, "user", 0, username, false, "locked")
		apiErr(w, "尝试过于频繁，请 15 分钟后再试", 429)
		return
	}
	row, okAuth, err := s.verifyUserCredential(r, username, password)
	if err != nil {
		s.recordLoginAttempt(r, "user", 0, username, false, "db_error")
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	if !okAuth {
		s.throttleFail("user", ip)
		s.throttleFail("user_usr", userKey)
		s.recordLoginAttempt(r, "user", appInt(row, "id"), username, false, "bad_cred")
		apiErr(w, "用户名或密码错误", 401)
		return
	}
	s.throttleClear("user", ip)
	s.throttleClear("user_usr", userKey)
	uid := appInt(row, "id")
	if strings.TrimSpace(strOf(row, "email")) != "" && appInt(row, "email_verified") == 1 {
		apiErr(w, "该账号已绑定邮箱，请直接登录", 400)
		return
	}
	email, msg := normalizeEmail(strOf(body, "email"))
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	conflict, cerr := s.emailBindEmailInUse(email, uid)
	if cerr != nil {
		logErr("email_bind", r, "查询邮箱占用失败", cerr)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	if conflict {
		apiErr(w, "该邮箱已被其他账号使用", 400)
		return
	}
	plain, changed, pmsg := emailBindPassword(password, strOf(body, "new_password"))
	if pmsg != "" {
		apiErr(w, pmsg, 400)
		return
	}
	if s.App.Redis == nil {
		apiErr(w, "服务暂时不可用，请稍后重试", 503)
		return
	}
	hash, herr := HashPassword(plain)
	if herr != nil {
		logErr("email_bind", r, "生成密码哈希失败", herr)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	platformMsg, perr := s.App.RemoteAuthSendBindCode(email, plain, strOf(row, "username"))
	if perr != nil {
		logErr("email_bind", r, "向认证平台发送验证码失败", perr)
		apiErr(w, "认证平台暂时不可用，请稍后重试", 503)
		return
	}
	if platformMsg != "" {
		apiErr(w, emailBindPlatformMessage(platformMsg), 400)
		return
	}
	token, terr := app.RandomToken(24)
	if terr != nil {
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	ticket := emailBindTicket{
		UID: uid, Username: strOf(row, "username"), Email: email,
		PassHash: hash, OldHash: strOf(row, "pass_hash"), PasswordChanged: changed,
	}
	raw, _ := json.Marshal(ticket)
	if err := s.App.Redis.SetEX(emailBindTicketKey(token), emailBindTicketTTL, string(raw)); err != nil {
		logErr("email_bind", r, "保存邮箱绑定票据失败", err)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	apiOK(w, map[string]any{"bind_token": token, "email": email})
}

// userEmailBindVerify 补邮箱第二步：平台验证码通过后写入本地邮箱与密码并建立会话。
func (s *Server) userEmailBindVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, "仅支持 POST", 405)
		return
	}
	body, ok := decodeAnonymousBody(w, r)
	if !ok {
		return
	}
	token := strings.TrimSpace(strOf(body, "bind_token"))
	code := strings.TrimSpace(strOf(body, "code"))
	if token == "" {
		apiErr(w, "请先获取邮箱验证码", 400)
		return
	}
	if code == "" {
		apiErr(w, "请填写邮箱验证码", 400)
		return
	}
	if s.App.Redis == nil {
		apiErr(w, "服务暂时不可用，请稍后重试", 503)
		return
	}
	key := emailBindTicketKey(token)
	raw, gerr := s.App.Redis.Get(key)
	if gerr != nil && !errors.Is(gerr, redisclient.ErrNil) {
		logErr("email_bind", r, "读取邮箱绑定票据失败", gerr)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	var ticket emailBindTicket
	if raw == "" || json.Unmarshal([]byte(raw), &ticket) != nil || ticket.UID <= 0 || ticket.Email == "" {
		apiErr(w, "验证码已过期，请重新发送", 400)
		return
	}
	row, qerr := s.App.DB.QueryRow(
		"SELECT id, username, pass_hash, level, enabled, status, email, email_verified FROM users WHERE id = ? LIMIT 1", ticket.UID)
	if qerr == mydb.ErrNoRows {
		s.App.Redis.Del(key)
		apiErr(w, "账号不存在或已停用，请重新登录", 401)
		return
	}
	if qerr != nil {
		logErr("email_bind", r, "查询用户账号失败", qerr)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	if appInt(row, "enabled") != 1 || appInt(row, "status") == 2 || appInt(row, "status") == 0 {
		s.App.Redis.Del(key)
		s.recordLoginAttempt(r, "user", ticket.UID, ticket.Username, false, "disabled")
		apiErr(w, "账户已被禁用", 403)
		return
	}
	if strOf(row, "pass_hash") != ticket.OldHash {
		s.App.Redis.Del(key)
		apiErr(w, "账号信息已变化，请重新登录后重试", 409)
		return
	}
	if appInt(row, "email_verified") == 1 {
		s.App.Redis.Del(key)
		apiErr(w, "该账号已完成邮箱绑定，请直接登录", 400)
		return
	}
	conflict, cerr := s.emailBindEmailInUse(ticket.Email, ticket.UID)
	if cerr != nil {
		logErr("email_bind", r, "查询邮箱占用失败", cerr)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	if conflict {
		s.App.Redis.Del(key)
		apiErr(w, "该邮箱已被其他账号使用", 400)
		return
	}
	platformMsg, perr := s.App.RemoteAuthVerifyBindCode(ticket.Email, code)
	if perr != nil {
		logErr("email_bind", r, "认证平台验证码校验失败", perr)
		apiErr(w, "认证平台暂时不可用，请稍后重试", 503)
		return
	}
	if platformMsg != "" {
		apiErr(w, emailBindPlatformMessage(platformMsg), 400)
		return
	}
	affected, _, uerr := s.App.DB.Exec(
		"UPDATE users SET email = ?, email_verified = 1, pass_hash = ? WHERE id = ? AND pass_hash = ? AND email_verified = 0",
		ticket.Email, ticket.PassHash, ticket.UID, ticket.OldHash)
	if uerr != nil {
		if isDupKeyError(uerr) {
			s.App.Redis.Del(key)
			apiErr(w, "该邮箱已被其他账号使用", 400)
			return
		}
		logErr("email_bind", r, "保存邮箱与密码失败", uerr)
		apiErr(w, "保存邮箱失败，请稍后重试", 500)
		return
	}
	s.App.Redis.Del(key)
	if affected == 0 {
		logErr("email_bind", r, "平台已验证但本地未更新（账号信息已变化）", nil)
		apiErr(w, "账号信息已变化，请重新登录后重试", 409)
		return
	}
	s.App.CacheClear("keys")
	if ticket.PasswordChanged {
		s.App.RevokeUserAuthTokens(ticket.UID)
	}
	ip := clientIP(r)
	s.throttleClear("user", ip)
	s.throttleClear("user_usr", strings.ToLower(ticket.Username))
	s.App.RecordLoginIP(ticket.UID, ip)
	s.recordLoginAttempt(r, "user", ticket.UID, ticket.Username, true, "")
	_, sid := s.sess.create(ticket.UID, ticket.Username, "user")
	if sid == "" {
		apiErr(w, "会话服务暂不可用", 503)
		return
	}
	setSessionCookie(w, r, "user", sid)
	apiOK(w, map[string]any{"user": map[string]any{
		"id": ticket.UID, "username": ticket.Username, "level": appInt(row, "level"),
	}})
}
