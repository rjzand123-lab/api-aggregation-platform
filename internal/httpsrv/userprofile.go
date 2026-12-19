// 用户个人中心：改昵称、绑定邮箱（预留验证）、修改密码。
package httpsrv

import (
	"log"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
)

const nicknameMaxRunes = 30

// emailPattern 邮箱格式校验（长度上限另行检查，避免超长正则回溯）。
var emailPattern = regexp.MustCompile(`^[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}$`)

// normalizeNickname 归一昵称：去首尾空白、限长、拒绝控制字符；空串表示恢复显示用户名。
func normalizeNickname(raw string) (string, string) {
	n := strings.TrimSpace(raw)
	if utf8.RuneCountInString(n) > nicknameMaxRunes {
		return "", "昵称最多 30 个字"
	}
	for _, r := range n {
		if r < 0x20 || r == 0x7f {
			return "", "昵称不能包含换行或控制字符"
		}
	}
	return n, ""
}

// normalizeEmail 归一邮箱：去首尾空白并转小写，返回空串表示校验失败。
func normalizeEmail(raw string) (string, string) {
	e := strings.ToLower(strings.TrimSpace(raw))
	if e == "" {
		return "", "请填写邮箱"
	}
	if len(e) > 254 || !emailPattern.MatchString(e) {
		return "", "邮箱格式不正确"
	}
	return e, ""
}

// userProfileHandler 个人中心路由分发（profile_update / email_bind / password_change）。
func (s *Server) userProfileHandler(w http.ResponseWriter, r *http.Request, route string, _ *session, user map[string]any) {
	uid := appInt(user, "id")
	switch route {
	case "profile_update":
		s.userProfileUpdate(w, r, uid)
	case "email_bind":
		s.userEmailBind(w, r, uid)
	case "password_change":
		s.userPasswordChange(w, r, uid)
	}
}

// userProfileUpdate 修改昵称；空昵称表示清空、恢复显示用户名。
func (s *Server) userProfileUpdate(w http.ResponseWriter, r *http.Request, uid int) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	nick, msg := normalizeNickname(strOf(body, "nickname"))
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	if _, _, uerr := s.App.DB.Exec("UPDATE users SET nickname = ? WHERE id = ?", nick, uid); uerr != nil {
		logErr("profile_update", r, "保存昵称失败", uerr)
		apiErr(w, "保存失败，请稍后重试", 500)
		return
	}
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{"nickname": nick})
}

// userEmailBind 绑定邮箱：当前直接保存并标记未验证，验证流程留给后续登录系统对接。
func (s *Server) userEmailBind(w http.ResponseWriter, r *http.Request, uid int) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	email, msg := normalizeEmail(strOf(body, "email"))
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	_, qerr := s.App.DB.QueryRow("SELECT id FROM users WHERE email = ? AND id <> ? LIMIT 1", email, uid)
	if qerr == nil {
		apiErr(w, "该邮箱已被其他账号绑定", 400)
		return
	}
	if qerr != mydb.ErrNoRows {
		logErr("email_bind", r, "查询邮箱占用失败", qerr)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	if _, _, uerr := s.App.DB.Exec("UPDATE users SET email = ?, email_verified = 0 WHERE id = ?", email, uid); uerr != nil {
		logErr("email_bind", r, "保存邮箱失败", uerr)
		apiErr(w, "保存失败，请稍后重试", 500)
		return
	}
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{"email": email, "email_verified": false})
}

// userPasswordChange 修改自己的密码：校验当前密码、写新哈希、踢掉其它设备会话。
func (s *Server) userPasswordChange(w http.ResponseWriter, r *http.Request, uid int) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	oldPass := strOf(body, "old_password")
	newPass := strOf(body, "new_password")
	if msg := validatePassChangeInput(oldPass, newPass); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	uidKey := app.Itoa(uid)
	if s.throttleLocked("user_pass_change", uidKey) {
		apiErr(w, "尝试过于频繁，请 15 分钟后再试", 429)
		return
	}
	row, qerr := s.App.DB.QueryRow("SELECT pass_hash FROM users WHERE id = ? AND enabled = 1 LIMIT 1", uid)
	if qerr == mydb.ErrNoRows {
		apiErr(w, "账号不存在或已停用", 401)
		return
	}
	if qerr != nil {
		logErr("user_pass_change", r, "读取用户密码哈希失败", qerr)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	ok, verr := VerifyPassword(strOf(row, "pass_hash"), oldPass)
	if verr != nil {
		logErr("user_pass_change", r, "用户密码哈希无法解析", verr)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	if !ok {
		s.throttleFail("user_pass_change", uidKey)
		apiErr(w, "当前密码不正确", 400)
		return
	}
	hash, herr := HashPassword(newPass)
	if herr != nil {
		apiErr(w, "密码哈希失败", 500)
		return
	}
	affected, _, uerr := s.App.DB.Exec("UPDATE users SET pass_hash = ? WHERE id = ? AND enabled = 1", hash, uid)
	if uerr != nil {
		logErr("user_pass_change", r, "更新用户密码失败", uerr)
		apiErr(w, "更新失败，请稍后重试", 500)
		return
	}
	if affected == 0 {
		apiErr(w, "账号不存在或已停用", 400)
		return
	}
	s.throttleClear("user_pass_change", uidKey)
	revoked := s.sess.delByUID(uid, "user", sessionID(r, "user"))
	// 2026-12-19 审查修复：改密同时撤销已签发的访问令牌，否则旧令牌仍可调用
	s.App.RevokeUserAuthTokens(uid)
	log.Printf("user_audit action=pass_change user_id=%d ip=%s revoked_sessions=%d", uid, clientIP(r), revoked)
	apiOK(w, map[string]any{"revoked_sessions": revoked})
}
