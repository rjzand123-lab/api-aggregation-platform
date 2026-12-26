// 用户注册（2026-12-21）：邮箱 + 验证码注册；远端认证模式优先平台，失败回落本地。
// 发送验证码与最终提交共用 parseRegisterForm 一套校验；成功后直接建会话。
package httpsrv

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
)

const registerCodeSentMsg = "验证码已发送至您的邮箱"

// registerForm 注册提交字段（发送验证码与最终注册共用同一套校验）。
type registerForm struct {
	Email     string
	Username  string
	Password  string
	Password2 string
	Invite    string
}

// parseRegisterForm 解析并校验注册表单；错误文案为空表示通过。
func parseRegisterForm(body map[string]any) (registerForm, string) {
	f := registerForm{
		Username:  strings.TrimSpace(strOf(body, "username")),
		Password:  strOf(body, "password"),
		Password2: strOf(body, "password2"),
		Invite:    strings.TrimSpace(strOf(body, "invite")),
	}
	email, msg := normalizeEmail(strOf(body, "email"))
	if msg != "" {
		return f, msg
	}
	f.Email = email
	if msg := registerUsernameInvalidMsg(f.Username); msg != "" {
		return f, msg
	}
	if msg := app.RegisterValidatePassword(f.Password); msg != "" {
		return f, msg
	}
	if f.Password2 == "" || f.Password != f.Password2 {
		return f, "两次输入的密码不一致"
	}
	return f, ""
}

// registerEmailTaken 本地是否已有该邮箱账号（忽略大小写）。
func (s *Server) registerEmailTaken(email string) (bool, error) {
	_, err := s.App.DB.QueryRow("SELECT id FROM users WHERE LOWER(email) = ? LIMIT 1", email)
	if err != nil {
		if errors.Is(err, mydb.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// registerUsernameTaken 本地是否已有该用户名。
func (s *Server) registerUsernameTaken(username string) (bool, error) {
	_, err := s.App.DB.QueryRow("SELECT id FROM users WHERE username = ? LIMIT 1", username)
	if err != nil {
		if errors.Is(err, mydb.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// invalidateAuthCodes 把该邮箱某类型的未使用验证码全部作废，避免新旧来源混淆。
func (s *Server) invalidateAuthCodes(email, typ string) {
	if _, _, err := s.App.DB.Exec(
		"UPDATE user_auth_codes SET used = 1 WHERE email = ? AND type = ? AND used = 0", email, typ); err != nil {
		logErr("user_auth", nil, "清理旧验证码失败 email="+email+" type="+typ, err)
	}
}

// userRegisterSend 处理 route=register_send：校验注册信息并发送邮箱验证码。
func (s *Server) userRegisterSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, "仅支持 POST", 405)
		return
	}
	ip := clientIP(r)
	if s.throttleLockedN("reg_send", ip, 20) {
		apiErr(w, "操作过于频繁，请稍后再试", 429)
		return
	}
	s.throttleHitWin("reg_send", ip, throttleWindowSec)
	body, ok := decodeAnonymousBody(w, r)
	if !ok {
		return
	}
	f, msg := parseRegisterForm(body)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	if taken, err := s.registerEmailTaken(f.Email); err != nil {
		logErr("register", r, "查询邮箱占用失败", err)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	} else if taken {
		apiErr(w, "该邮箱已注册", 400)
		return
	}
	if taken, err := s.registerUsernameTaken(f.Username); err != nil {
		logErr("register", r, "查询用户名占用失败", err)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	} else if taken {
		apiErr(w, "用户名已存在", 400)
		return
	}
	if s.App.UserAuthMode() == "remote" {
		pmsg, err := s.App.RemoteAuthSendBindCode(f.Email, f.Password, f.Username)
		if err == nil && !app.RemoteAuthPlatformFault(pmsg) {
			if pmsg != "" {
				apiErr(w, strings.TrimSpace(pmsg), 400)
				return
			}
			s.invalidateAuthCodes(f.Email, "register")
			apiOK(w, map[string]any{"message": registerCodeSentMsg})
			return
		}
		logErr("register", r, "远端发送注册验证码失败，回落本地", err)
	}
	s.registerSendLocal(w, r, f)
}

// registerSendLocal 本地模式（或远端故障回落）生成并保存注册验证码。
func (s *Server) registerSendLocal(w http.ResponseWriter, r *http.Request, f registerForm) {
	if cd := s.App.UserAuthCodeCooldown(f.Email); cd > 0 {
		apiErr(w, "验证码发送过于频繁，请 "+app.Itoa(cd)+" 秒后再试", 400)
		return
	}
	hash, herr := HashPassword(f.Password)
	if herr != nil {
		apiErr(w, "密码处理失败，请稍后重试", 500)
		return
	}
	code, cerr := app.RandomDigits(6)
	if cerr != nil {
		apiErr(w, "验证码生成失败", 500)
		return
	}
	pending, _ := json.Marshal(map[string]any{
		"email": f.Email, "password_hash": hash, "username": f.Username,
	})
	if err := s.App.SaveUserAuthCode(f.Email, "register", code, string(pending)); err != nil {
		logErr("register", r, "保存注册验证码失败", err)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	if err := s.authSendCodeMail(f.Email, code, "register", ""); err != nil {
		logErr("register", r, "发送注册验证码邮件失败", err)
	}
	apiOK(w, map[string]any{"message": registerCodeSentMsg})
}

// userRegister 处理 route=register：校验邮箱验证码后完成注册并登录。
func (s *Server) userRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, "仅支持 POST", 405)
		return
	}
	ip := clientIP(r)
	if s.throttleLocked("user", ip) {
		apiErr(w, "尝试过于频繁，请 15 分钟后再试", 429)
		return
	}
	body, ok := decodeAnonymousBody(w, r)
	if !ok {
		return
	}
	f, msg := parseRegisterForm(body)
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	code := strings.TrimSpace(strOf(body, "code"))
	if code == "" {
		apiErr(w, "请填写邮箱验证码", 400)
		return
	}
	if s.App.UserAuthMode() == "remote" {
		rec, err := s.App.LatestUserAuthCode(f.Email, "register")
		if err != nil {
			logErr("register", r, "查询注册验证码失败", err)
			apiErr(w, "服务暂时不可用，请稍后重试", 500)
			return
		}
		if rec == nil {
			s.registerRemoteVerify(w, r, f, code)
			return
		}
	}
	s.registerLocalVerify(w, r, f, code)
}

// registerRemoteVerify 远端校验注册验证码并完成本地映射；平台故障时尝试本地兜底。
func (s *Server) registerRemoteVerify(w http.ResponseWriter, r *http.Request, f registerForm, code string) {
	pmsg, err := s.App.RemoteAuthVerifyBindCode(f.Email, code)
	if err != nil || app.RemoteAuthPlatformFault(pmsg) {
		logErr("register", r, "远端注册验证码校验失败，尝试回落本地", err)
		if rec, qerr := s.App.LatestUserAuthCode(f.Email, "register"); qerr == nil && rec != nil {
			s.registerLocalVerify(w, r, f, code)
			return
		}
		apiErr(w, "认证平台暂时不可用，请稍后重试", 503)
		return
	}
	if pmsg != "" {
		apiErr(w, strings.TrimSpace(pmsg), 400)
		return
	}
	if taken, terr := s.registerEmailTaken(f.Email); terr != nil {
		logErr("register", r, "查询邮箱占用失败", terr)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	} else if taken {
		apiErr(w, "该邮箱已注册", 400)
		return
	}
	hash, herr := HashPassword(f.Password)
	if herr != nil {
		apiErr(w, "密码处理失败，请稍后重试", 500)
		return
	}
	s.finishUserRegister(w, r, f.Email, f.Username, hash, f.Invite)
}

// registerLocalVerify 校验本地注册验证码，并从待验证数据恢复用户名与密码哈希。
func (s *Server) registerLocalVerify(w http.ResponseWriter, r *http.Request, f registerForm, code string) {
	rec, emsg, err := s.App.ConsumeUserAuthCode(f.Email, "register", code)
	if err != nil {
		logErr("register", r, "校验注册验证码失败", err)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	if emsg != "" {
		apiErr(w, emsg, 400)
		return
	}
	var pending struct {
		Email        string `json:"email"`
		PasswordHash string `json:"password_hash"`
		Username     string `json:"username"`
	}
	if err := json.Unmarshal([]byte(rec.Data), &pending); err != nil ||
		pending.Email != f.Email || pending.PasswordHash == "" || pending.Username == "" {
		apiErr(w, "注册信息已过期，请重新注册", 400)
		return
	}
	if ok, verr := VerifyPassword(pending.PasswordHash, f.Password); verr != nil || !ok {
		apiErr(w, "密码已变更，请重新获取验证码", 400)
		return
	}
	if taken, terr := s.registerEmailTaken(f.Email); terr != nil {
		logErr("register", r, "查询邮箱占用失败", terr)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	} else if taken {
		apiErr(w, "该邮箱已注册", 400)
		return
	}
	s.finishUserRegister(w, r, f.Email, pending.Username, pending.PasswordHash, f.Invite)
}

// finishUserRegister 注册落库、邀请赠包、建会话并返回用户信息。
func (s *Server) finishUserRegister(w http.ResponseWriter, r *http.Request, email, username, passHash, inviteCode string) {
	if taken, err := s.registerUsernameTaken(username); err != nil {
		logErr("register", r, "查询用户名占用失败", err)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	} else if taken {
		suffix, rerr := app.RandomDigits(4)
		if rerr != nil {
			suffix = "0000"
		}
		username = app.TruncRunes(username, 50-len([]rune(suffix))-1) + "_" + suffix
	}
	inviterID := s.App.InviterIDByCode(inviteCode)
	var inviterArg any
	if inviterID > 0 {
		inviterArg = inviterID
	}
	_, lastID, err := s.App.DB.Exec(
		"INSERT INTO users (username, pass_hash, level, enabled, email, email_verified, status, inviter_id) VALUES (?,?,0,1,?,1,1,?)",
		username, passHash, email, inviterArg)
	if err != nil {
		if isDupKeyError(err) {
			if taken, _ := s.registerEmailTaken(email); taken {
				apiErr(w, "该邮箱已注册", 400)
				return
			}
			apiErr(w, "用户名已存在", 400)
			return
		}
		logErr("register", r, "注册落库失败", err)
		apiErr(w, "注册失败，请稍后重试", 500)
		return
	}
	newID := int(lastID)
	if inviterID > 0 {
		s.App.GrantInviteSignupBonus(inviterID, newID)
	}
	s.recordLoginAttempt(r, "user", newID, username, true, "register")
	_, sessID := s.sess.create(newID, username, "user")
	if sessID == "" {
		apiErr(w, "会话服务暂不可用", 503)
		return
	}
	setSessionCookie(w, r, "user", sessID)
	apiOK(w, map[string]any{"user": map[string]any{
		"id": newID, "username": username, "level": 0,
	}})
}

// isDupKeyError 判断唯一键冲突（MySQL 1062）
//
// 并发同名注册时先查重会漏，真正的拦截在这里：把它翻译成「用户名已存在」
// 而不是 500，否则用户看到的是「注册失败」却不知道为什么。
func isDupKeyError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "error 1062") || strings.Contains(msg, "duplicate entry")
}

// registerUsernameInvalidMsg 注册用户名规则；合法返回空串
//
// 与前端正则逐字一致（3-50 位，字母/数字/下划线/短横线/中文）。
// 按 rune 计数：中文用户名按字节算会被误判超长。
func registerUsernameInvalidMsg(name string) string {
	n := len([]rune(name))
	if n < 3 || n > 50 {
		return "用户名长度须为 3-50 个字符"
	}
	for _, c := range name {
		if c == '_' || c == '-' ||
			(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			(c >= 0x4e00 && c <= 0x9fa5) {
			continue
		}
		return "用户名只能包含字母、数字、下划线、短横线或中文"
	}
	return ""
}
