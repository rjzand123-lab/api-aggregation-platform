// 本地用户系统认证接口（对齐 88 认证平台文档）：注册、验证码、登录、找回密码、当前用户。
package httpsrv

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"aiapigo/internal/app"
)

// userAuthOK 认证平台格式成功响应：{"ok":true,"data":...,"message":...}
func userAuthOK(w http.ResponseWriter, data any, message string) {
	resp := map[string]any{"ok": true}
	if data != nil {
		resp["data"] = data
	}
	if message != "" {
		resp["message"] = message
	}
	writeJSON(w, http.StatusOK, resp)
}

// userAuthOKNull 成功响应且显式返回 data 为 null（重置密码接口契约）
func userAuthOKNull(w http.ResponseWriter, message string) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": nil, "message": message})
}

// userAuthErr 认证平台格式错误响应：{"ok":false,"error":...}
func userAuthErr(w http.ResponseWriter, msg string, code int) {
	writeJSON(w, code, map[string]any{"ok": false, "error": msg})
}

// authVerifyAPIKey 校验应用 API Key + HMAC 签名；失败已写响应返回 false
func (s *Server) authVerifyAPIKey(w http.ResponseWriter, r *http.Request, body, needPerm string) bool {
	prefix := strings.TrimSpace(r.Header.Get("X-Api-Key"))
	sig := strings.TrimSpace(r.Header.Get("X-Signature"))
	if prefix == "" || sig == "" {
		userAuthErr(w, "缺少 API Key 或签名", http.StatusUnauthorized)
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if _, nonce, _, ok := app.ParseSigHeader(sig); !ok || nonce == "" {
			userAuthErr(w, "缺少 nonce（防重放）", http.StatusUnauthorized)
			return false
		}
	}
	ok, msg := s.App.VerifyUserAuthSignature(prefix, sig, body, needPerm)
	if !ok && s.App.UserAuthMode() == "remote" {
		if rok, _ := s.App.VerifyConfiguredRemoteSignature(prefix, sig, body); rok {
			ok, msg = true, ""
		}
	}
	if !ok {
		userAuthErr(w, msg, http.StatusUnauthorized)
		return false
	}
	return true
}

// authPermissionForPath 端点对应的 API Key 权限名
func authPermissionForPath(method, path string) string {
	switch path {
	case "register":
		return "auth.register"
	case "login":
		return "auth.login"
	case "verify-mfa":
		return "auth.verify"
	case "password-reset", "password-reset-confirm", "password-reset/confirm":
		return "auth.password_reset"
	case "me":
		return "auth.me"
	case "batch-import":
		return "auth.batch_import"
	}
	return ""
}

// proxyAuthToRemote 远程模式：把请求原样转发给认证平台；远端不可用时返回 false 由调用方回落本地。
func (s *Server) proxyAuthToRemote(w http.ResponseWriter, r *http.Request, body []byte) bool {
	base := strings.TrimRight(s.App.UserAuthRemoteURL(), "/")
	target := base + r.URL.Path
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	req, err := http.NewRequest(r.Method, target, strings.NewReader(string(body)))
	if err != nil {
		logErr("user_auth", r, "创建远端认证请求失败", err)
		return false
	}
	for _, h := range []string{"Content-Type", "X-Api-Key", "X-Signature", "Authorization", "Cookie"} {
		if v := r.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		logErr("user_auth", r, "请求远端认证平台失败", err)
		return false
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 500 {
		logErr("user_auth", r, "远端认证平台返回服务端错误", nil)
		return false
	}
	var check map[string]any
	if err := json.Unmarshal(data, &check); err != nil {
		logErr("user_auth", r, "远端认证平台返回非 JSON 响应", err)
		return false
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(resp.StatusCode)
	w.Write(data)
	return true
}

// authReadBody 读请求体并做上限保护
func authReadBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.Body == nil {
		return []byte{}, true
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyAnonymous))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			userAuthErr(w, "请求体过大", http.StatusRequestEntityTooLarge)
			return nil, false
		}
		userAuthErr(w, "请求体必须是合法的 JSON", http.StatusBadRequest)
		return nil, false
	}
	return raw, true
}

// authJSON 解析请求体 JSON（非对象返回空 map）
func authJSON(body []byte) map[string]any {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil || m == nil {
		return map[string]any{}
	}
	return m
}

// authUserJSON 终端用户公开字段（对齐文档）
func authUserJSON(row map[string]any) map[string]any {
	return map[string]any{
		"id":             appInt(row, "id"),
		"email":          strOf(row, "email"),
		"username":       strOf(row, "username"),
		"status":         userAuthStatus(row),
		"ban_reason":     nullableStrValue(row, "ban_reason"),
		"email_verified": appInt(row, "email_verified"),
		"last_login_at":  nullableStrValue(row, "last_login_at"),
		"created_at":     strOf(row, "created_at"),
	}
}

// userAuthStatus 用户状态：1正常 2封禁 0禁用
func userAuthStatus(row map[string]any) int {
	if appInt(row, "enabled") != 1 {
		return 0
	}
	if st := appInt(row, "status"); st > 0 {
		return st
	}
	return 1
}

// authEmailValid 邮箱格式校验（复用 normalizeEmail）
func authEmailValid(email string) bool {
	_, msg := normalizeEmail(email)
	return msg == ""
}

// authUserByEmail 按邮箱查用户
func (s *Server) authUserByEmail(email string) (map[string]any, error) {
	return s.App.DB.QueryRow(
		"SELECT * FROM users WHERE email = ? LIMIT 1", email)
}

// authUserByLogin 按邮箱或用户名查用户
func (s *Server) authUserByLogin(login string) (map[string]any, error) {
	return s.App.DB.QueryRow(
		"SELECT * FROM users WHERE email = ? OR username = ? LIMIT 1", login, login)
}

// errMailNotConfigured 邮件服务未配置：调用方只记日志，不向用户回显
var errMailNotConfigured = errors.New("邮件服务未配置")

// authSendCodeMail 发验证码邮件（失败只记日志，不回显内部原因）
func (s *Server) authSendCodeMail(email, code, typ, from string) error {
	cfg := s.App.UserAuthMailConfigFromSettings()
	if strings.TrimSpace(from) != "" {
		cfg.From = strings.TrimSpace(from)
	}
	if cfg.APIURL == "" || cfg.APIKey == "" {
		// 未配置邮件：不把验证码写日志（日志可读即等于账号可被接管）
		logErr("user_auth", nil, "邮件服务未配置，验证码无法发送 email="+email, nil)
		return errMailNotConfigured
	}
	actions := map[string]string{"register": "完成注册", "login": "登录账户", "reset": "重置密码"}
	action := actions[typ]
	if action == "" {
		action = "验证"
	}
	appName := s.App.SettingGet("site_name", "API 聚合网站")
	subject := "【" + appName + "】验证码"
	body := app.UserAuthMailBody(appName, code, action, int(s.App.UserAuthCodeTTL().Minutes()))
	return s.App.SendUserAuthMail(cfg, email, subject, body)
}

// ---- 接口处理器 ----

// handleUserAuthAPI 认证接口入口（/api/v1/auth/*）
func (s *Server) handleUserAuthAPI(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/auth/"), ".php")
	bodyBytes := []byte{}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		var ok bool
		bodyBytes, ok = authReadBody(w, r)
		if !ok {
			return
		}
	}
	bodyStr := string(bodyBytes)
	if s.App.UserAuthMode() == "remote" {
		if s.proxyAuthToRemote(w, r, bodyBytes) {
			return
		}
	}
	if !s.authVerifyAPIKey(w, r, bodyStr, authPermissionForPath(r.Method, path)) {
		return
	}
	body := authJSON(bodyBytes)

	switch path {
	case "register":
		s.authRegister(w, r, body)
	case "verify-mfa":
		s.authVerifyMFA(w, r, body)
	case "login":
		s.authLogin(w, r, body)
	case "password-reset":
		s.authPasswordReset(w, r, body)
	case "password-reset-confirm":
		s.authPasswordResetConfirm(w, r, body)
	case "password-reset/confirm":
		s.authPasswordResetConfirm(w, r, body)
	case "me":
		s.authMe(w, r)
	case "batch-import":
		s.authBatchImport(w, r, body)
	default:
		userAuthErr(w, "未知接口", http.StatusNotFound)
	}
}
