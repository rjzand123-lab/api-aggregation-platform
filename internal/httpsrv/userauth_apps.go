// 开发者密钥管理与头像举报接口：/api/v1/apps/{app_id}/keys 与 /api/v1/apps/self/avatar-report（兼容 .php 后缀）。
package httpsrv

import (
	"net/http"
	"strconv"
	"strings"

	"aiapigo/internal/mydb"
)

// handleUserAuthApps 处理 /api/v1/apps/* 下的密钥管理与头像举报。
func (s *Server) handleUserAuthApps(w http.ResponseWriter, r *http.Request) {
	bodyBytes := []byte{}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		var ok bool
		bodyBytes, ok = authReadBody(w, r)
		if !ok {
			return
		}
	}
	if s.App.UserAuthMode() == "remote" && s.proxyAuthToRemote(w, r, bodyBytes) {
		return
	}
	path := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/apps/"), ".php")
	switch {
	case path == "self":
		s.authAppsSelf(w, r, string(bodyBytes))
	case path == "self/avatar-report":
		s.handleAvatarReport(w, r, string(bodyBytes))
	case strings.HasSuffix(path, "/keys"):
		s.handleAppKeys(w, r, strings.TrimSuffix(path, "/keys"), string(bodyBytes))
	default:
		userAuthErr(w, "未知接口", http.StatusNotFound)
	}
}

// handleAvatarReport 头像举报：GET 查询被举报列表，POST 提交举报。
func (s *Server) handleAvatarReport(w http.ResponseWriter, r *http.Request, bodyStr string) {
	if !s.authVerifyAPIKey(w, r, bodyStr, "users.manage") {
		return
	}
	if r.Method == http.MethodGet {
		rows, err := s.App.DB.Query(
			"SELECT id, email, username, avatar_status, avatar_report_status, avatar_report_reason, avatar_reported_at " +
				"FROM users WHERE avatar_report_status <> '' ORDER BY avatar_reported_at DESC, id DESC")
		if err != nil {
			userAuthErr(w, "服务暂时不可用，请稍后重试", http.StatusInternalServerError)
			return
		}
		list := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			list = append(list, map[string]any{
				"id":            appInt(row, "id"),
				"email":         strOf(row, "email"),
				"username":      strOf(row, "username"),
				"avatar_status": strOf(row, "avatar_status"),
				"report_status": strOf(row, "avatar_report_status"),
				"report_reason": strOf(row, "avatar_report_reason"),
				"reported_at":   strOf(row, "avatar_reported_at"),
			})
		}
		userAuthOK(w, list, "ok")
		return
	}
	if r.Method != http.MethodPost {
		userAuthErr(w, "仅支持 GET/POST", http.StatusMethodNotAllowed)
		return
	}
	body := authJSON([]byte(bodyStr))
	uid := appInt(body, "user_id")
	reason := strings.TrimSpace(strOf(body, "reason"))
	if len([]rune(reason)) > 200 {
		reason = string([]rune(reason)[:200])
	}
	row, err := s.App.DB.QueryRow("SELECT id, avatar_url FROM users WHERE id = ? LIMIT 1", uid)
	if err != nil || row == nil {
		userAuthErr(w, "终端用户不存在", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(strOf(row, "avatar_url")) == "" {
		userAuthErr(w, "该用户没有头像", http.StatusBadRequest)
		return
	}
	if _, _, err := s.App.DB.Exec(
		"UPDATE users SET avatar_report_status = 'pending', avatar_report_reason = ?, avatar_reported_at = NOW() WHERE id = ?",
		reason, uid); err != nil {
		userAuthErr(w, "操作失败，请稍后重试", http.StatusInternalServerError)
		return
	}
	review, rerr := s.App.StrictRecheckAvatar(uid)
	if rerr != nil {
		userAuthOK(w, map[string]any{"status": "pending"}, "举报已受理，头像已进入人工复审")
		return
	}
	userAuthOK(w, map[string]any{"status": review.Status}, "举报已受理")
}

// handleAppKeys 开发者密钥管理：仅管理员会话可调用（对应认证平台的开发者 Session）。
func (s *Server) handleAppKeys(w http.ResponseWriter, r *http.Request, appIDText, bodyStr string) {
	sess, _, ok := s.currentSession(r, "admin")
	if !ok || !s.adminAlive(r, sess) {
		userAuthErr(w, "未登录或没有权限", http.StatusUnauthorized)
		return
	}
	appID, err := strconv.Atoi(strings.TrimSpace(appIDText))
	if err != nil || appID <= 0 {
		userAuthErr(w, "应用不存在", http.StatusBadRequest)
		return
	}
	if r.Method != http.MethodPost {
		userAuthErr(w, "仅支持 POST", http.StatusMethodNotAllowed)
		return
	}
	if !checkCSRF(r, sess) {
		userAuthErr(w, "CSRF 校验失败，请刷新页面重试", http.StatusForbidden)
		return
	}
	body := authJSON([]byte(bodyStr))
	action := strings.TrimSpace(strOf(body, "action"))
	keyID := appInt(body, "key_id")
	switch action {
	case "list":
		s.appKeysList(w, appID)
	case "generate":
		prefix, secret, fullKey, err := s.createUserAuthKey(appID, `["auth.register","auth.login","auth.verify","auth.password_reset","auth.me"]`, 60)
		if err != nil {
			userAuthErr(w, "生成密钥失败", http.StatusInternalServerError)
			return
		}
		userAuthOK(w, map[string]any{"prefix": prefix, "secret": secret, "api_key": fullKey},
			"API Key 已生成，请立即保存")
	case "rotate":
		s.appKeyRotate(w, appID, keyID)
	case "revoke":
		if _, _, err := s.App.DB.Exec(
			"UPDATE app_api_keys SET status = 0 WHERE id = ? AND app_id = ?", keyID, appID); err != nil {
			userAuthErr(w, "操作失败", http.StatusInternalServerError)
			return
		}
		userAuthOK(w, nil, "密钥已吊销")
	default:
		userAuthErr(w, "无效操作", http.StatusBadRequest)
	}
}

// appKeysList 列出某个应用的密钥（不返回 secret）。
func (s *Server) appKeysList(w http.ResponseWriter, appID int) {
	rows, err := s.App.DB.Query(
		"SELECT id, prefix, permissions, rate_limit, status, last_used_at, expires_at, created_at "+
			"FROM app_api_keys WHERE app_id = ? ORDER BY id DESC", appID)
	if err != nil {
		userAuthErr(w, "查询失败", http.StatusInternalServerError)
		return
	}
	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, map[string]any{
			"id": appInt(row, "id"), "prefix": strOf(row, "prefix"),
			"permissions": strOf(row, "permissions"), "rate_limit": appInt(row, "rate_limit"),
			"status": appInt(row, "status"), "last_used_at": nullableStrValue(row, "last_used_at"),
			"expires_at": nullableStrValue(row, "expires_at"), "created_at": strOf(row, "created_at"),
		})
	}
	userAuthOK(w, map[string]any{"keys": list}, "ok")
}

// appKeyRotate 轮换指定应用的密钥：旧密钥失效，生成新密钥。
func (s *Server) appKeyRotate(w http.ResponseWriter, appID, keyID int) {
	row, err := s.App.DB.QueryRow(
		"SELECT permissions, rate_limit FROM app_api_keys WHERE id = ? AND app_id = ? LIMIT 1", keyID, appID)
	if err != nil {
		if err == mydb.ErrNoRows || row == nil {
			userAuthErr(w, "密钥不存在", http.StatusBadRequest)
			return
		}
		userAuthErr(w, "查询失败", http.StatusInternalServerError)
		return
	}
	if _, _, err := s.App.DB.Exec("UPDATE app_api_keys SET status = 0, rotated_at = NOW() WHERE id = ? AND app_id = ?", keyID, appID); err != nil {
		userAuthErr(w, "操作失败", http.StatusInternalServerError)
		return
	}
	perms := strOf(row, "permissions")
	if perms == "" {
		perms = `["auth.register","auth.login","auth.verify","auth.password_reset","auth.me"]`
	}
	prefix, secret, fullKey, err := s.createUserAuthKey(appID, perms, appInt(row, "rate_limit"))
	if err != nil {
		userAuthErr(w, "生成密钥失败", http.StatusInternalServerError)
		return
	}
	userAuthOK(w, map[string]any{"prefix": prefix, "secret": secret, "api_key": fullKey}, "密钥已轮换")
}
