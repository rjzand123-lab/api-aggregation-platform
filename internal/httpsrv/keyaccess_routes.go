// 阶段 7 T7.4：密钥访问控制路由（用户端 + 管理端各两条：get / update）。
// 两个入口共用解析/落库（parseKeyAccessLimits + keyAccessUpdateSet），差别只在
// 归属校验：用户端 WHERE id = ? AND user_id = ?，管理端 WHERE id = ?（改 id 不能
// 改到别人密钥）。未提交的字段保持原值语义，见各 handler 注释。
package httpsrv

import (
	"net/http"
	"strings"
)

// userKeysKeyAccessGet key_access_get：读自己密钥的访问控制配置（只读）
func (s *Server) userKeysKeyAccessGet(w http.ResponseWriter, r *http.Request, user map[string]any) {
	uid := appInt(user, "id")
	keyID := keyAccessQueryID(r)
	if keyID <= 0 {
		keyID = appIntBody(r)
	}
	row, err := s.App.DB.QueryRow(
		"SELECT ip_whitelist, ip_blacklist, allowed_models, allowed_sources, max_concurrent, tpm_limit "+
			"FROM client_keys WHERE id = ? AND user_id = ?", keyID, uid)
	if err != nil || row == nil {
		apiErr(w, "密钥不存在", 404)
		return
	}
	apiOK(w, keyAccessPayload(row))
}

// userKeysKeyAccessUpdate key_access_update：**用户自己**改密钥的访问控制。
//
// 与 key_limit_update 分开路由的理由：那一条是「偏好」字段，本条改的是
// 「权限」字段（IP 白/黑名单、模型/源白名单、并发/TPM 上限）。权限类
// 字段只有在用户显式提交时才更新（未传保持原值），不会因老表单缺字段被清空。
func (s *Server) userKeysKeyAccessUpdate(w http.ResponseWriter, r *http.Request, user map[string]any) {
	uid := appInt(user, "id")
	body, _ := decodeJSONBody(r)
	keyID := appInt(body, "id")
	if keyID <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	row, err := s.App.DB.QueryRow(
		"SELECT id FROM client_keys WHERE id = ? AND user_id = ?", keyID, uid)
	if err != nil || row == nil {
		apiErr(w, "密钥不存在", 400)
		return
	}
	limits, ok := parseKeyAccessLimits(body)
	if !ok {
		apiErr(w, "并发上限与 TPM 上限必须是非负整数", 400)
		return
	}
	setSQL, args := keyAccessUpdateSet(limits)
	if _, _, err := s.App.DB.Exec(
		"UPDATE client_keys SET "+setSQL+" WHERE id = ? AND user_id = ?",
		append(args, keyID, uid)...); err != nil {
		apiErr(w, "保存失败", 500)
		return
	}
	// 鉴权缓存里是 client_keys 整行：必须清，否则新配置要等 TTL 才生效。
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{
		"ip_whitelist": limits.IPWhitelist, "ip_blacklist": limits.IPBlacklist,
		"allowed_models": limits.AllowedModels, "allowed_sources": limits.AllowedSources,
		"max_concurrent": limits.MaxConcurrent, "tpm_limit": limits.TPMLimit,
	})
}

// adminKeyAccessGet key_access_get：管理员读任意密钥的访问控制配置
func (s *Server) adminKeyAccessGet(w http.ResponseWriter, r *http.Request) {
	keyID := keyAccessQueryID(r)
	if keyID <= 0 {
		keyID = appIntBody(r)
	}
	row, err := s.App.DB.QueryRow(
		"SELECT ip_whitelist, ip_blacklist, allowed_models, allowed_sources, max_concurrent, tpm_limit "+
			"FROM client_keys WHERE id = ?", keyID)
	if err != nil || row == nil {
		apiErr(w, "密钥不存在", 400)
		return
	}
	apiOK(w, keyAccessPayload(row))
}

// adminKeyAccessUpdate key_access_update：管理员改任意密钥的访问控制配置
func (s *Server) adminKeyAccessUpdate(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	keyID := appInt(body, "id")
	if keyID <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	row, err := s.App.DB.QueryRow("SELECT id FROM client_keys WHERE id = ?", keyID)
	if err != nil || row == nil {
		apiErr(w, "密钥不存在", 400)
		return
	}
	limits, ok := parseKeyAccessLimits(body)
	if !ok {
		apiErr(w, "并发上限与 TPM 上限必须是非负整数", 400)
		return
	}
	setSQL, args := keyAccessUpdateSet(limits)
	if _, _, err := s.App.DB.Exec("UPDATE client_keys SET "+setSQL+" WHERE id = ?",
		append(args, keyID)...); err != nil {
		apiErr(w, "更新失败", 500)
		return
	}
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{
		"ip_whitelist": limits.IPWhitelist, "ip_blacklist": limits.IPBlacklist,
		"allowed_models": limits.AllowedModels, "allowed_sources": limits.AllowedSources,
		"max_concurrent": limits.MaxConcurrent, "tpm_limit": limits.TPMLimit,
	})
}

// keyAccessQueryID 读 query 里的 id（只读路由用；解析失败返回 0）。
//
// 不用通用的 queryInt：adminrbac.go 已有同名函数（别的任务的），
// 这里用专属名字避免重名与职责混淆。
func keyAccessQueryID(r *http.Request) int {
	if r == nil || r.URL == nil {
		return 0
	}
	return atoiSafe(strings.TrimSpace(r.URL.Query().Get("id")))
}

// appIntBody 读 body 里的 id（GET 无 body 时返回 0，由 queryInt 兜底）
func appIntBody(r *http.Request) int {
	if r == nil || r.Body == nil {
		return 0
	}
	body, err := decodeJSONBody(r)
	if err != nil {
		return 0
	}
	return appInt(body, "id")
}
