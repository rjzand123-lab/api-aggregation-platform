// 本地用户系统的终端用户管理接口（/api/v1/apps/self.php）：列表与封禁/解封/禁用/删除/重置密码。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
)

// handleUserAuthAppsSelf 处理 /api/v1/apps/self.php（GET 列表 / POST 管理）
func (s *Server) handleUserAuthAppsSelf(w http.ResponseWriter, r *http.Request) {
	bodyBytes, ok := authReadBody(w, r)
	if !ok {
		return
	}
	bodyStr := string(bodyBytes)
	if s.App.UserAuthMode() == "remote" {
		if s.proxyAuthToRemote(w, r, bodyBytes) {
			return
		}
	}
	if !s.authVerifyAPIKey(w, r, bodyStr, "users.manage") {
		return
	}
	if r.Method == http.MethodGet {
		s.authAppsSelfList(w, r)
		return
	}
	if r.Method != http.MethodPost {
		userAuthErr(w, "仅支持 GET/POST", http.StatusMethodNotAllowed)
		return
	}
	body := authJSON(bodyBytes)
	s.authAppsSelfManage(w, r, body)
}

// authAppsSelfList 获取终端用户列表
func (s *Server) authAppsSelfList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.App.DB.Query(
		"SELECT id, email, username, enabled, status, ban_reason, email_verified, last_login_at, created_at " +
			"FROM users WHERE email IS NOT NULL AND email <> '' ORDER BY id DESC")
	if err != nil {
		logErr("user_auth", r, "查询终端用户列表失败", err)
		userAuthErr(w, "服务暂时不可用，请稍后重试", http.StatusInternalServerError)
		return
	}
	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, map[string]any{
			"id":             appInt(row, "id"),
			"email":          strOf(row, "email"),
			"username":       strOf(row, "username"),
			"status":         userAuthStatus(row),
			"ban_reason":     nullableStrValue(row, "ban_reason"),
			"email_verified": appInt(row, "email_verified"),
			"last_login_at":  nullableStrValue(row, "last_login_at"),
			"created_at":     strOf(row, "created_at"),
		})
	}
	userAuthOK(w, list, "ok")
}

// authAppsSelfManage 管理终端用户：ban/unban/disable/delete/reset_password
func (s *Server) authAppsSelfManage(w http.ResponseWriter, r *http.Request, body map[string]any) {
	uid := appInt(body, "user_id")
	action := strings.TrimSpace(strOf(body, "action"))
	row, err := s.App.DB.QueryRow("SELECT id, username FROM users WHERE id = ? LIMIT 1", uid)
	if err != nil {
		if err == mydb.ErrNoRows || row == nil {
			userAuthErr(w, "终端用户不存在", http.StatusBadRequest)
			return
		}
		logErr("user_auth", r, "查询终端用户失败", err)
		userAuthErr(w, "服务暂时不可用，请稍后重试", http.StatusInternalServerError)
		return
	}
	switch action {
	case "ban":
		reason := strings.TrimSpace(strOf(body, "reason"))
		if len([]rune(reason)) > 200 {
			reason = string([]rune(reason)[:200])
		}
		if _, _, err := s.App.DB.Exec("UPDATE users SET status = 2, ban_reason = ? WHERE id = ?", reason, uid); err != nil {
			userAuthErr(w, "操作失败，请稍后重试", http.StatusInternalServerError)
			return
		}
		s.App.RevokeUserAuthTokens(uid)
		s.sess.delByUID(uid, "user", "")
		userAuthOK(w, nil, "终端用户已封禁")
	case "unban":
		if _, _, err := s.App.DB.Exec("UPDATE users SET status = 1, ban_reason = '' WHERE id = ?", uid); err != nil {
			userAuthErr(w, "操作失败，请稍后重试", http.StatusInternalServerError)
			return
		}
		userAuthOK(w, nil, "终端用户已解封")
	case "disable":
		if _, _, err := s.App.DB.Exec("UPDATE users SET status = 0, enabled = 0 WHERE id = ?", uid); err != nil {
			userAuthErr(w, "操作失败，请稍后重试", http.StatusInternalServerError)
			return
		}
		s.App.RevokeUserAuthTokens(uid)
		s.sess.delByUID(uid, "user", "")
		userAuthOK(w, nil, "终端用户已禁用")
	case "delete":
		if err := s.deleteUserCascade(uid); err != nil {
			logErr("user_auth", r, "删除终端用户失败", err)
			userAuthErr(w, "操作失败，请稍后重试", http.StatusInternalServerError)
			return
		}
		s.App.CacheClear("keys")
		s.App.CacheClear("sources")
		userAuthOK(w, nil, "终端用户已删除")
	case "reset_password":
		newPassword := strOf(body, "new_password")
		if msg := app.RegisterValidatePassword(newPassword); msg != "" {
			userAuthErr(w, msg, http.StatusBadRequest)
			return
		}
		hash, herr := HashPassword(newPassword)
		if herr != nil {
			userAuthErr(w, "密码处理失败，请稍后重试", http.StatusInternalServerError)
			return
		}
		if _, _, err := s.App.DB.Exec("UPDATE users SET pass_hash = ? WHERE id = ?", hash, uid); err != nil {
			userAuthErr(w, "操作失败，请稍后重试", http.StatusInternalServerError)
			return
		}
		s.App.RevokeUserAuthTokens(uid)
		s.sess.delByUID(uid, "user", "")
		userAuthOK(w, nil, "密码已重置，终端用户需重新登录")
	case "set_avatar":
		avatarURL := strings.TrimSpace(strOf(body, "avatar_url"))
		if !validAvatarURL(avatarURL) {
			userAuthErr(w, "头像地址必须是 http/https 链接", http.StatusBadRequest)
			return
		}
		status := "approved"
		if avatarURL == "" {
			status = ""
		}
		if _, _, err := s.App.DB.Exec("UPDATE users SET avatar_url = ?, avatar_status = ? WHERE id = ?", avatarURL, status, uid); err != nil {
			userAuthErr(w, "操作失败，请稍后重试", http.StatusInternalServerError)
			return
		}
		userAuthOK(w, map[string]any{"avatar": avatarURL, "status": status, "reason": ""}, "头像已更新")
	default:
		userAuthErr(w, "无效操作", http.StatusBadRequest)
	}
}

// deleteUserCascade 删除用户并清理其密钥、源、额度与令牌
func (s *Server) deleteUserCascade(uid int) error {
	return s.App.DB.Tx(func(tx *mydb.Tx) error {
		rows, err := tx.Query("SELECT id FROM api_sources WHERE user_id = ?", uid)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if _, _, err := tx.Exec("DELETE FROM source_keys WHERE source_id = ?", intOfAny(row, "id")); err != nil {
				return err
			}
		}
		for _, q := range []string{
			"DELETE FROM api_sources WHERE user_id = ?",
			"DELETE FROM client_keys WHERE user_id = ?",
			"DELETE FROM user_extra_grant_batches WHERE user_id = ?",
			"DELETE FROM user_tier_plans WHERE user_id = ?",
			"DELETE FROM user_grant_batches WHERE user_id = ?",
			"DELETE FROM balance_logs WHERE user_id = ?",
			"DELETE FROM user_auth_tokens WHERE user_id = ?",
			"DELETE FROM user_auth_codes WHERE email = (SELECT email FROM users WHERE id = ?)",
			"UPDATE redeem_codes SET used_by = NULL WHERE used_by = ?",
		} {
			if _, _, err := tx.Exec(q, uid); err != nil {
				return err
			}
		}
		if _, _, err := tx.Exec("DELETE FROM users WHERE id = ?", uid); err != nil {
			return err
		}
		return nil
	})
}
