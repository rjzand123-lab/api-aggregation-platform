// 管理端：本地用户系统配置（模式切换、远程地址、发信配置、应用 API 密钥）。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

func (s *Server) adminSettingsUserAuth(w http.ResponseWriter, r *http.Request, route string, _ *session) {
	switch route {
	case "user_auth_settings":
		s.adminUserAuthSettings(w, r)
	case "user_auth_set":
		s.adminUserAuthSet(w, r)
	case "user_auth_keys":
		s.adminUserAuthKeys(w, r)
	case "user_auth_key_create":
		s.adminUserAuthKeyCreate(w, r)
	case "user_auth_key_rotate":
		s.adminUserAuthKeyRotate(w, r)
	case "user_auth_key_revoke":
		s.adminUserAuthKeyRevoke(w, r)
	}
}

// remoteKeyConfigured 远端 API Key 是否为完整可用形态（prefix.secret）
func remoteKeyConfigured(a *app.App) bool {
	_, _, ok := a.RemoteAuthKeyParts()
	return ok
}

// adminUserAuthSettings 读取当前用户系统配置
func (s *Server) adminUserAuthSettings(w http.ResponseWriter, r *http.Request) {
	cfg := s.App.UserAuthMailConfigFromSettings()
	apiOK(w, map[string]any{
		"mode":           s.App.UserAuthMode(),
		"remote_url":     s.App.UserAuthRemoteURL(),
		"remote_key_set": remoteKeyConfigured(s.App),
		"mail_api_url":   cfg.APIURL,
		"mail_from":      cfg.From,
		"mail_key_set":   cfg.APIKey != "",
		"code_expire":    int(s.App.UserAuthCodeTTL().Minutes()),
		"token_expire":   int(s.App.UserAuthTokenTTL().Hours()),
	})
}

// adminUserAuthSet 保存用户系统配置
func (s *Server) adminUserAuthSet(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	if v, ok := body["mode"].(string); ok && v != "" {
		if v != "local" && v != "remote" {
			apiErr(w, "模式只能是 local 或 remote", 400)
			return
		}
		if err := s.App.SettingPut("user_auth_mode", v); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
	}
	for key, field := range map[string]string{
		"user_auth_remote_url":   "remote_url",
		"user_auth_mail_api_url": "mail_api_url",
		"user_auth_mail_from":    "mail_from",
	} {
		if v, ok := body[field].(string); ok {
			if err := s.App.SettingPut(key, strings.TrimSpace(v)); err != nil {
				apiErr(w, "保存失败", 500)
				return
			}
		}
	}
	// 密钥类字段：只在填写了新值时覆盖，空值表示保持原样；远端 Key 加密保存
	if v, ok := body["remote_key"].(string); ok && strings.TrimSpace(v) != "" {
		enc, eerr := s.App.KeyEncrypt(strings.TrimSpace(v))
		if eerr != nil {
			apiErr(w, "加密密钥不可用，无法保存", 500)
			return
		}
		if err := s.App.SettingPut("user_auth_remote_key", enc); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
	}
	if v, ok := body["mail_api_key"].(string); ok && strings.TrimSpace(v) != "" {
		if err := s.App.SettingPut("user_auth_mail_api_key", strings.TrimSpace(v)); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
	}
	apiOK(w, map[string]any{"saved": true})
}

// adminUserAuthKeys 列出应用 API 密钥（不返回明文）
func (s *Server) adminUserAuthKeys(w http.ResponseWriter, r *http.Request) {
	rows, err := s.App.DB.Query(
		"SELECT id, prefix, permissions, rate_limit, status, last_used_at, expires_at, created_at " +
			"FROM app_api_keys ORDER BY id DESC")
	if err != nil {
		apiErr(w, "查询失败", 500)
		return
	}
	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, map[string]any{
			"id":           appInt(row, "id"),
			"prefix":       strOf(row, "prefix"),
			"permissions":  strOf(row, "permissions"),
			"rate_limit":   appInt(row, "rate_limit"),
			"status":       appInt(row, "status"),
			"last_used_at": nullableStrValue(row, "last_used_at"),
			"expires_at":   nullableStrValue(row, "expires_at"),
			"created_at":   strOf(row, "created_at"),
		})
	}
	apiOK(w, map[string]any{"keys": list})
}

// adminUserAuthKeyCreate 生成新的应用 API 密钥（secret 仅本次显示）
func (s *Server) adminUserAuthKeyCreate(w http.ResponseWriter, r *http.Request) {
	prefix, secret, fullKey, err := app.GenAppAPIKey()
	if err != nil {
		apiErr(w, "生成密钥失败", 500)
		return
	}
	encSecret, eerr := s.App.KeyEncrypt(secret)
	if eerr != nil {
		apiErr(w, "加密密钥不可用，无法保存", 500)
		return
	}
	perms := `["auth.register","auth.login","auth.verify","auth.password_reset","auth.me"]`
	if _, _, err := s.App.DB.Exec(
		"INSERT INTO app_api_keys (app_id, prefix, secret, permissions, rate_limit, status) VALUES (1,?,?,?,60,1)",
		prefix, encSecret, perms); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	apiOK(w, map[string]any{"prefix": prefix, "secret": secret, "api_key": fullKey,
		"message": "API Key 已生成，请立即保存，关闭后无法再次查看"})
}

// adminUserAuthKeyRotate 轮换密钥：旧密钥立即失效，生成新密钥
func (s *Server) adminUserAuthKeyRotate(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	id := appInt(body, "key_id")
	row, err := s.App.DB.QueryRow("SELECT id, permissions, rate_limit FROM app_api_keys WHERE id = ? LIMIT 1", id)
	if err != nil || row == nil {
		apiErr(w, "密钥不存在", 400)
		return
	}
	if _, _, err := s.App.DB.Exec("UPDATE app_api_keys SET status = 0, rotated_at = NOW() WHERE id = ?", id); err != nil {
		apiErr(w, "操作失败", 500)
		return
	}
	prefix, secret, fullKey, gerr := app.GenAppAPIKey()
	if gerr != nil {
		apiErr(w, "生成密钥失败", 500)
		return
	}
	encSecret, eerr := s.App.KeyEncrypt(secret)
	if eerr != nil {
		apiErr(w, "加密密钥不可用，无法保存", 500)
		return
	}
	perms := strOf(row, "permissions")
	if perms == "" {
		perms = `["auth.register","auth.login","auth.verify","auth.password_reset","auth.me"]`
	}
	if _, _, err := s.App.DB.Exec(
		"INSERT INTO app_api_keys (app_id, prefix, secret, permissions, rate_limit, status) VALUES (1,?,?,?,?,1)",
		prefix, encSecret, perms, appInt(row, "rate_limit")); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	apiOK(w, map[string]any{"prefix": prefix, "secret": secret, "api_key": fullKey,
		"message": "密钥已轮换，新密钥如下"})
}

// adminUserAuthKeyRevoke 吊销密钥
func (s *Server) adminUserAuthKeyRevoke(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	id := appInt(body, "key_id")
	if _, _, err := s.App.DB.Exec("UPDATE app_api_keys SET status = 0 WHERE id = ?", id); err != nil {
		apiErr(w, "操作失败", 500)
		return
	}
	apiOK(w, map[string]any{"message": "密钥已吊销"})
}

// adminUserAuthPermsJSON 给密钥管理页的权限说明（保留给前端展示）
func adminUserAuthPermsJSON() string {
	b, _ := json.Marshal([]string{
		"auth.register", "auth.login", "auth.verify",
		"auth.password_reset", "auth.me", "auth.batch_import", "users.manage",
	})
	return string(b)
}
