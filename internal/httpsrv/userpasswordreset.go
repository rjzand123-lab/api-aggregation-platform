// 用户端找回密码（2026-12-21）：邮箱验证码重置；远端优先，失败回落本地。
// 发送接口不暴露邮箱是否存在；本地模式先查账号再落验证码。
package httpsrv

import (
	"errors"
	"net/http"
	"strings"

	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
)

const passwordResetSentMsg = "如果该邮箱已注册，重置邮件已发送"

// userPasswordResetSend 处理 route=password_reset_send：发送重置验证码。
func (s *Server) userPasswordResetSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, "仅支持 POST", 405)
		return
	}
	ip := clientIP(r)
	if s.throttleLockedN("pwd_reset", ip, 20) {
		apiErr(w, "操作过于频繁，请稍后再试", 429)
		return
	}
	s.throttleHitWin("pwd_reset", ip, throttleWindowSec)
	body, ok := decodeAnonymousBody(w, r)
	if !ok {
		return
	}
	email, msg := normalizeEmail(strOf(body, "email"))
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	if s.App.UserAuthMode() == "remote" {
		pmsg, err := s.App.RemoteAuthSendResetCode(email)
		if err == nil && !app.RemoteAuthPlatformFault(pmsg) {
			s.invalidateAuthCodes(email, "reset")
			apiOK(w, map[string]any{"message": passwordResetSentMsg})
			return
		}
		logErr("password_reset", r, "远端发送重置验证码失败，回落本地", err)
	}
	s.passwordResetSendLocal(w, r, email)
}

// passwordResetSendLocal 本地发送重置验证码；邮箱不存在也回同一句文案。
func (s *Server) passwordResetSendLocal(w http.ResponseWriter, r *http.Request, email string) {
	if cd := s.App.UserAuthCodeCooldown(email); cd > 0 {
		apiErr(w, "验证码发送过于频繁，请 "+app.Itoa(cd)+" 秒后再试", 400)
		return
	}
	row, err := s.authUserByEmail(email)
	if err != nil && !errors.Is(err, mydb.ErrNoRows) {
		logErr("password_reset", r, "查询重置邮箱失败", err)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	if row != nil {
		code, cerr := app.RandomDigits(6)
		if cerr == nil {
			if serr := s.App.SaveUserAuthCode(email, "reset", code, ""); serr == nil {
				if merr := s.authSendCodeMail(email, code, "reset", ""); merr != nil {
					logErr("password_reset", r, "发送重置验证码邮件失败", merr)
				}
			} else {
				logErr("password_reset", r, "保存重置验证码失败", serr)
			}
		}
	}
	apiOK(w, map[string]any{"message": passwordResetSentMsg})
}

// userPasswordResetConfirm 处理 route=password_reset_confirm：校验验证码并写入新密码。
func (s *Server) userPasswordResetConfirm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, "仅支持 POST", 405)
		return
	}
	ip := clientIP(r)
	if s.throttleLockedN("pwd_reset_try", ip, 30) {
		apiErr(w, "操作过于频繁，请稍后再试", 429)
		return
	}
	s.throttleHitWin("pwd_reset_try", ip, throttleWindowSec)
	body, ok := decodeAnonymousBody(w, r)
	if !ok {
		return
	}
	email, msg := normalizeEmail(strOf(body, "email"))
	if msg != "" {
		apiErr(w, msg, 400)
		return
	}
	code := strings.TrimSpace(strOf(body, "code"))
	password := strOf(body, "password")
	password2 := strOf(body, "password2")
	if code == "" {
		apiErr(w, "请填写邮箱验证码", 400)
		return
	}
	if msg := app.RegisterValidatePassword(password); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	if password2 == "" || password != password2 {
		apiErr(w, "两次输入的密码不一致", 400)
		return
	}
	if s.App.UserAuthMode() == "remote" {
		rec, err := s.App.LatestUserAuthCode(email, "reset")
		if err != nil {
			logErr("password_reset", r, "查询重置验证码失败", err)
			apiErr(w, "服务暂时不可用，请稍后重试", 500)
			return
		}
		if rec == nil {
			s.passwordResetRemoteConfirm(w, r, email, code, password)
			return
		}
	}
	s.passwordResetLocalConfirm(w, r, email, code, password)
}

// passwordResetRemoteConfirm 远端校验验证码并重置密码，成功后同步本地密码。
func (s *Server) passwordResetRemoteConfirm(w http.ResponseWriter, r *http.Request, email, code, password string) {
	pmsg, err := s.App.RemoteAuthConfirmReset(email, code, password)
	if err != nil || app.RemoteAuthPlatformFault(pmsg) {
		logErr("password_reset", r, "远端重置密码失败，尝试回落本地", err)
		if rec, qerr := s.App.LatestUserAuthCode(email, "reset"); qerr == nil && rec != nil {
			s.passwordResetLocalConfirm(w, r, email, code, password)
			return
		}
		apiErr(w, "认证平台暂时不可用，请稍后重试", 503)
		return
	}
	if pmsg != "" {
		apiErr(w, strings.TrimSpace(pmsg), 400)
		return
	}
	if _, serr := s.resetLocalPasswordByEmail(email, password); serr != nil {
		logErr("password_reset", r, "同步本地密码失败", serr)
	}
	apiOK(w, map[string]any{"message": "密码重置成功"})
}

// passwordResetLocalConfirm 本地校验验证码并重置密码。
func (s *Server) passwordResetLocalConfirm(w http.ResponseWriter, r *http.Request, email, code, password string) {
	_, emsg, err := s.App.ConsumeUserAuthCode(email, "reset", code)
	if err != nil {
		logErr("password_reset", r, "校验重置验证码失败", err)
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	if emsg != "" {
		apiErr(w, emsg, 400)
		return
	}
	found, serr := s.resetLocalPasswordByEmail(email, password)
	if serr != nil {
		logErr("password_reset", r, "重置本地密码失败", serr)
		apiErr(w, "重置失败，请稍后重试", 500)
		return
	}
	if !found {
		apiErr(w, "验证码错误或已过期", 400)
		return
	}
	apiOK(w, map[string]any{"message": "密码重置成功"})
}

// resetLocalPasswordByEmail 按邮箱更新本地密码并清空会话/令牌；返回是否找到本地账号。
func (s *Server) resetLocalPasswordByEmail(email, password string) (bool, error) {
	row, err := s.authUserByEmail(email)
	if err != nil {
		if errors.Is(err, mydb.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	if row == nil {
		return false, nil
	}
	uid := appInt(row, "id")
	hash, herr := HashPassword(password)
	if herr != nil {
		return false, herr
	}
	if _, _, uerr := s.App.DB.Exec("UPDATE users SET pass_hash = ? WHERE id = ?", hash, uid); uerr != nil {
		return false, uerr
	}
	s.App.RevokeUserAuthTokens(uid)
	s.sess.delByUID(uid, "user", "")
	return true, nil
}
