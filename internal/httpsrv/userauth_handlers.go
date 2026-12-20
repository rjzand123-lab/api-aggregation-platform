// 本地用户系统认证接口实现：注册、验证码、登录、找回密码、当前用户、批量导入。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"strings"

	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
)

// authRegister 终端用户注册第一步：发送验证码
func (s *Server) authRegister(w http.ResponseWriter, r *http.Request, body map[string]any) {
	if r.Method != http.MethodPost {
		userAuthErr(w, "仅支持 POST", http.StatusMethodNotAllowed)
		return
	}
	email, msg := normalizeEmail(strOf(body, "email"))
	if msg != "" {
		userAuthErr(w, "邮箱格式不正确", http.StatusBadRequest)
		return
	}
	password := strOf(body, "password")
	if msg := app.RegisterValidatePassword(password); msg != "" {
		userAuthErr(w, msg, http.StatusBadRequest)
		return
	}
	username := strings.TrimSpace(strOf(body, "username"))
	if username != "" {
		if msg := registerUsernameInvalidMsg(username); msg != "" {
			userAuthErr(w, msg, http.StatusBadRequest)
			return
		}
	}
	if row, err := s.authUserByEmail(email); err == nil && row != nil {
		userAuthErr(w, "该邮箱已注册", http.StatusBadRequest)
		return
	}
	if cd := s.App.UserAuthCodeCooldown(email); cd > 0 {
		userAuthErr(w, "验证码发送过于频繁，请 "+app.Itoa(cd)+" 秒后再试", http.StatusBadRequest)
		return
	}
	hash, herr := HashPassword(password)
	if herr != nil {
		userAuthErr(w, "密码处理失败，请稍后重试", http.StatusInternalServerError)
		return
	}
	code, cerr := app.RandomDigits(6)
	if cerr != nil {
		userAuthErr(w, "验证码生成失败", http.StatusInternalServerError)
		return
	}
	pending, _ := json.Marshal(map[string]any{
		"email": email, "password_hash": hash, "username": username,
	})
	if err := s.App.SaveUserAuthCode(email, "register", code, string(pending)); err != nil {
		logErr("user_auth", r, "保存注册验证码失败", err)
		userAuthErr(w, "服务暂时不可用，请稍后重试", http.StatusInternalServerError)
		return
	}
	if err := s.authSendCodeMail(email, code, "register", strOf(body, "from")); err != nil {
		logErr("user_auth", r, "发送注册验证码邮件失败", err)
	}
	userAuthOK(w, nil, "验证码已发送至您的邮箱")
}

// authVerifyMFA 验证验证码：register 完成注册，login 完成登录，reset 重置密码
func (s *Server) authVerifyMFA(w http.ResponseWriter, r *http.Request, body map[string]any) {
	if r.Method != http.MethodPost {
		userAuthErr(w, "仅支持 POST", http.StatusMethodNotAllowed)
		return
	}
	email, msg := normalizeEmail(strOf(body, "email"))
	if msg != "" {
		userAuthErr(w, "邮箱格式不正确", http.StatusBadRequest)
		return
	}
	code := strings.TrimSpace(strOf(body, "code"))
	typ := strings.TrimSpace(strOf(body, "type"))
	if code == "" || typ == "" {
		userAuthErr(w, "请提供邮箱、验证码和类型（register/login/reset）", http.StatusBadRequest)
		return
	}
	rec, emsg, err := s.App.ConsumeUserAuthCode(email, typ, code)
	if err != nil {
		logErr("user_auth", r, "校验验证码失败", err)
		userAuthErr(w, "服务暂时不可用，请稍后重试", http.StatusInternalServerError)
		return
	}
	if emsg != "" {
		userAuthErr(w, emsg, http.StatusBadRequest)
		return
	}
	switch typ {
	case "register":
		s.authRegisterAfterVerify(w, r, rec, email)
	case "reset":
		s.authResetAfterVerify(w, r, body, email)
	case "login":
		s.authLoginAfterVerify(w, r, email)
	default:
		userAuthErr(w, "未知验证码类型", http.StatusBadRequest)
	}
}

// authRegisterAfterVerify 注册完成：落库并签发 access_token
func (s *Server) authRegisterAfterVerify(w http.ResponseWriter, r *http.Request, rec *app.UserAuthCode, email string) {
	var pending struct {
		Email        string `json:"email"`
		PasswordHash string `json:"password_hash"`
		Username     string `json:"username"`
	}
	if err := json.Unmarshal([]byte(rec.Data), &pending); err != nil || pending.Email != email {
		userAuthErr(w, "注册信息已过期，请重新注册", http.StatusBadRequest)
		return
	}
	username := pending.Username
	if username == "" {
		username = strings.Split(email, "@")[0]
		if len([]rune(username)) < 3 {
			username = "u" + username + app.Itoa(rec.ID)
		}
	}
	if row, err := s.App.DB.QueryRow("SELECT id FROM users WHERE username = ? LIMIT 1", username); err == nil && row != nil {
		username = username + "_" + app.Itoa(rec.ID)
	}
	_, lastID, err := s.App.DB.Exec(
		"INSERT INTO users (username, pass_hash, level, enabled, email, email_verified, status) VALUES (?,?,0,1,?,1,1)",
		username, pending.PasswordHash, email)
	if err != nil {
		logErr("user_auth", r, "注册落库失败", err)
		userAuthErr(w, "注册失败，请稍后重试", http.StatusInternalServerError)
		return
	}
	uid := int(lastID)
	token, _, terr := s.App.IssueUserAuthToken(uid)
	if terr != nil {
		userAuthErr(w, "登录令牌签发失败", http.StatusInternalServerError)
		return
	}
	userAuthOK(w, map[string]any{
		"user_id": uid, "access_token": token,
		"expires_in": int(s.App.UserAuthTokenTTL().Seconds()),
	}, "注册成功")
}

// authLogin 终端用户登录（邮箱或用户名）
func (s *Server) authLogin(w http.ResponseWriter, r *http.Request, body map[string]any) {
	if r.Method != http.MethodPost {
		userAuthErr(w, "仅支持 POST", http.StatusMethodNotAllowed)
		return
	}
	login := strings.TrimSpace(strOf(body, "login"))
	if login == "" {
		login = strings.TrimSpace(strOf(body, "email"))
	}
	password := strOf(body, "password")
	if login == "" || password == "" {
		userAuthErr(w, "请输入邮箱/用户名和密码", http.StatusBadRequest)
		return
	}
	ip := clientIP(r)
	if s.throttleLocked("user", ip) {
		userAuthErr(w, "登录尝试过多，请15分钟后再试", http.StatusBadRequest)
		return
	}
	row, qerr := s.authUserByLogin(login)
	if qerr != nil && qerr != mydb.ErrNoRows {
		logErr("user_auth", r, "查询登录用户失败", qerr)
		userAuthErr(w, "服务暂时不可用，请稍后重试", http.StatusInternalServerError)
		return
	}
	if row == nil {
		s.throttleFail("user", ip)
		userAuthErr(w, "邮箱/用户名或密码错误", http.StatusBadRequest)
		return
	}
	verified, verr := VerifyPassword(strOf(row, "pass_hash"), password)
	if verr != nil || !verified {
		s.throttleFail("user", ip)
		userAuthErr(w, "邮箱/用户名或密码错误", http.StatusBadRequest)
		return
	}
	status := userAuthStatus(row)
	if status != 1 {
		if status == 2 {
			reason := strings.TrimSpace(strOf(row, "ban_reason"))
			if reason != "" {
				userAuthErr(w, "账户已被封禁："+reason, http.StatusForbidden)
			} else {
				userAuthErr(w, "账户已被封禁", http.StatusForbidden)
			}
		} else {
			userAuthErr(w, "账户已被禁用", http.StatusForbidden)
		}
		return
	}
	s.throttleClear("user", ip)
	s.UpgradePasswordIfNeeded("users", appInt(row, "id"), password, strOf(row, "pass_hash"))
	s.App.RecordLoginIP(appInt(row, "id"), ip)
	uid := appInt(row, "id")
	token, _, terr := s.App.IssueUserAuthToken(uid)
	if terr != nil {
		userAuthErr(w, "登录令牌签发失败", http.StatusInternalServerError)
		return
	}
	userAuthOK(w, map[string]any{
		"user_id": uid, "email": strOf(row, "email"), "access_token": token,
		"expires_in": int(s.App.UserAuthTokenTTL().Seconds()),
	}, "登录成功")
}

// authLoginAfterVerify 验证码登录完成：签发 access_token
func (s *Server) authLoginAfterVerify(w http.ResponseWriter, r *http.Request, email string) {
	row, err := s.authUserByEmail(email)
	if err != nil || row == nil {
		userAuthErr(w, "账户异常", http.StatusBadRequest)
		return
	}
	if userAuthStatus(row) != 1 {
		userAuthErr(w, "账户已被禁用", http.StatusBadRequest)
		return
	}
	uid := appInt(row, "id")
	token, _, terr := s.App.IssueUserAuthToken(uid)
	if terr != nil {
		userAuthErr(w, "登录令牌签发失败", http.StatusInternalServerError)
		return
	}
	s.App.RecordLoginIP(uid, clientIP(r))
	userAuthOK(w, map[string]any{
		"user_id": uid, "email": email, "access_token": token,
		"expires_in": int(s.App.UserAuthTokenTTL().Seconds()),
	}, "登录成功")
}

// authPasswordReset 发起密码重置（无论邮箱是否存在都返回 ok）
func (s *Server) authPasswordReset(w http.ResponseWriter, r *http.Request, body map[string]any) {
	if r.Method != http.MethodPost {
		userAuthErr(w, "仅支持 POST", http.StatusMethodNotAllowed)
		return
	}
	email, msg := normalizeEmail(strOf(body, "email"))
	if msg != "" {
		userAuthErr(w, "邮箱格式不正确", http.StatusBadRequest)
		return
	}
	if cd := s.App.UserAuthCodeCooldown(email); cd > 0 {
		userAuthErr(w, "验证码发送过于频繁，请 "+app.Itoa(cd)+" 秒后再试", http.StatusBadRequest)
		return
	}
	row, err := s.authUserByEmail(email)
	if err == nil && row != nil {
		code, cerr := app.RandomDigits(6)
		if cerr == nil {
			if serr := s.App.SaveUserAuthCode(email, "reset", code, ""); serr == nil {
				if merr := s.authSendCodeMail(email, code, "reset", strOf(body, "from")); merr != nil {
					logErr("user_auth", r, "发送重置验证码邮件失败", merr)
				}
			}
		}
	}
	userAuthOK(w, nil, "如果该邮箱已注册，重置邮件已发送")
}

// authPasswordResetConfirm 确认密码重置
func (s *Server) authPasswordResetConfirm(w http.ResponseWriter, r *http.Request, body map[string]any) {
	if r.Method != http.MethodPost {
		userAuthErr(w, "仅支持 POST", http.StatusMethodNotAllowed)
		return
	}
	email, msg := normalizeEmail(strOf(body, "email"))
	if msg != "" {
		userAuthErr(w, "邮箱格式不正确", http.StatusBadRequest)
		return
	}
	code := strings.TrimSpace(strOf(body, "code"))
	password := strOf(body, "password")
	if code == "" {
		userAuthErr(w, "参数不完整", http.StatusBadRequest)
		return
	}
	if msg := app.RegisterValidatePassword(password); msg != "" {
		userAuthErr(w, msg, http.StatusBadRequest)
		return
	}
	_, emsg, err := s.App.ConsumeUserAuthCode(email, "reset", code)
	if err != nil {
		logErr("user_auth", r, "校验重置验证码失败", err)
		userAuthErr(w, "服务暂时不可用，请稍后重试", http.StatusInternalServerError)
		return
	}
	if emsg != "" {
		userAuthErr(w, emsg, http.StatusBadRequest)
		return
	}
	s.authResetAfterVerify(w, r, body, email)
}

// authResetAfterVerify 重置密码落库（清空访问令牌强制重新登录）
func (s *Server) authResetAfterVerify(w http.ResponseWriter, r *http.Request, body map[string]any, email string) {
	newPassword := strOf(body, "new_password")
	if newPassword == "" {
		newPassword = strOf(body, "password")
	}
	if msg := app.RegisterValidatePassword(newPassword); msg != "" {
		userAuthErr(w, msg, http.StatusBadRequest)
		return
	}
	row, err := s.authUserByEmail(email)
	if err != nil || row == nil {
		userAuthErr(w, "验证码错误或已过期", http.StatusBadRequest)
		return
	}
	hash, herr := HashPassword(newPassword)
	if herr != nil {
		userAuthErr(w, "密码处理失败，请稍后重试", http.StatusInternalServerError)
		return
	}
	uid := appInt(row, "id")
	if _, _, uerr := s.App.DB.Exec("UPDATE users SET pass_hash = ? WHERE id = ?", hash, uid); uerr != nil {
		logErr("user_auth", r, "重置密码失败", uerr)
		userAuthErr(w, "重置失败，请稍后重试", http.StatusInternalServerError)
		return
	}
	s.App.RevokeUserAuthTokens(uid)
	s.sess.delByUID(uid, "user", "")
	userAuthOKNull(w, "密码重置成功")
}

// authMe 获取当前用户信息（Bearer access_token）
func (s *Server) authMe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		userAuthErr(w, "仅支持 GET", http.StatusMethodNotAllowed)
		return
	}
	authHeader := r.Header.Get("Authorization")
	if !strings.HasPrefix(authHeader, "Bearer ") {
		userAuthErr(w, "未登录或 token 无效", http.StatusUnauthorized)
		return
	}
	token := strings.TrimSpace(authHeader[7:])
	if token == "" {
		userAuthErr(w, "未登录或 token 无效", http.StatusUnauthorized)
		return
	}
	row, err := s.App.UserByAuthToken(token)
	if err != nil {
		logErr("user_auth", r, "查询令牌用户失败", err)
		userAuthErr(w, "服务暂时不可用，请稍后重试", http.StatusInternalServerError)
		return
	}
	if row == nil || userAuthStatus(row) != 1 {
		userAuthErr(w, "未登录或 token 无效", http.StatusUnauthorized)
		return
	}
	userAuthOK(w, map[string]any{"user": authUserJSON(row)}, "ok")
}

// authBatchImport 批量导入用户（需要 users 管理权限与 nonce 防重放）
func (s *Server) authBatchImport(w http.ResponseWriter, r *http.Request, body map[string]any) {
	if r.Method != http.MethodPost {
		userAuthErr(w, "仅支持 POST", http.StatusMethodNotAllowed)
		return
	}
	usersRaw, ok := body["users"].([]any)
	if !ok || len(usersRaw) == 0 {
		userAuthErr(w, "请提供用户数组", http.StatusBadRequest)
		return
	}
	if len(usersRaw) > 100 {
		userAuthErr(w, "单次最多导入 100 条用户", http.StatusBadRequest)
		return
	}
	imported := []string{}
	skipped := []string{}
	errorsList := []string{}
	for _, item := range usersRaw {
		m, _ := item.(map[string]any)
		email, msg := normalizeEmail(strOf(m, "email"))
		if msg != "" {
			errorsList = append(errorsList, "邮箱格式不正确")
			continue
		}
		password := strOf(m, "password")
		if msg := app.RegisterValidatePassword(password); msg != "" {
			errorsList = append(errorsList, email+"："+msg)
			continue
		}
		if row, err := s.authUserByEmail(email); err == nil && row != nil {
			skipped = append(skipped, email)
			continue
		}
		hash, herr := HashPassword(password)
		if herr != nil {
			errorsList = append(errorsList, email+"：密码处理失败")
			continue
		}
		username := strings.TrimSpace(strOf(m, "username"))
		if username == "" {
			username = strings.Split(email, "@")[0]
		}
		if row, err := s.App.DB.QueryRow("SELECT id FROM users WHERE username = ? LIMIT 1", username); err == nil && row != nil {
			skipped = append(skipped, email)
			continue
		}
		if _, _, err := s.App.DB.Exec(
			"INSERT INTO users (username, pass_hash, level, enabled, email, email_verified, status) VALUES (?,?,0,1,?,1,1)",
			username, hash, email); err != nil {
			errorsList = append(errorsList, email+"：保存失败")
			continue
		}
		imported = append(imported, email)
	}
	userAuthOK(w, map[string]any{
		"imported_count": len(imported), "imported": imported,
		"skipped_count": len(skipped), "skipped": skipped,
		"errors": errorsList,
	}, "批量导入完成")
}
