// 管理端 API（/api/admin.php?route=...）。
//
// 对齐 PHP api/admin.php + api/admin-routes/*：
//
//	route 查询参数分发；写操作必须带 X-CSRF-Token；
//	响应统一 {"ok":true,"data":...} / {"ok":false,"error":"..."}
//
// 未迁移的路由明确返回 503（绝不静默返回空数据）。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/mydb"
)

// adminRoutes 已迁移的管理端路由
var adminRoutes = map[string]bool{
	"csrf": true, "logout": true, "me": true, "dashboard": true,
	"users": true, "user_create": true, "user_set_level": true,
	"user_toggle": true, "user_reset_pass": true, "user_sources": true,
	"keys": true, "key_create": true, "key_toggle": true, "key_delete": true,
	"key_type_update": true, "key_ds_toggle": true, "key_rep_toggle": true,
	"key_prefer_toggle": true, "key_batch": true,
	"logs": true, "logs_purge": true, "log_payload": true,
	"balance_adjust": true, "balance_logs": true, "key_quotas": true, "key_quota_set": true,
	"price_list": true, "price_save": true, "price_delete": true, "billing_switch": true,
	"price_group_save": true, "price_group_assign": true, "price_models": true,
	"redeem_create": true, "redeem_list": true, "redeem_void": true,
	"sources": true, "source_save": true, "source_delete": true,
	"source_toggle": true, "source_clone": true,
	"source_fetch_models": true, "source_test": true, "balance": true, "source_speed_test": true, "source_probe_thinking": true,
	"models": true, "model_save": true, "model_toggle": true,
	"register_status": true, "register_set": true,
	"session_settings": true, "session_set": true,
	"marketing_settings": true, "marketing_set": true,
	"naming_settings": true, "naming_set": true,
	"routing_settings": true, "routing_set": true,
	"debug_status": true, "debug_set": true, "debug_log": true,
	"proxy_get": true, "proxy_save": true, "mihomo_control": true,
	"proxy_nodes": true, "proxy_node_select": true,
	"relay_sources": true, "relay_status": true,
	"quality_settings": true, "quality_set": true,
	"repetition_settings": true, "repetition_set": true,
	"payload_settings": true, "payload_set": true,
	"cdn_settings": true, "cdn_set": true, "debug_clear_log": true,
	"wb_protocols": true, "wb_fetch_models": true, "wb_credits": true, "wb_checkin": true,
	"wb_login_start": true, "wb_login_poll": true, "wb_probe_effort": true,
	"kiro_device_start": true, "kiro_device_poll": true,
	"qoder_pat_login": true, "qoder_probe": true, "qoder_credits": true, "qoder_checkin": true,
	"qwencode_device_start": true, "qwencode_device_poll": true,
	"geminicli_creds_check": true, "geminicli_probe": true, "iflow_probe": true,
	"trae_probe": true, "trae_credits": true, "trae_checkin": true, "trae_rates": true,
	"relay_checkin_save": true, "relay_checkin_all": true, "relay_credits_refresh": true,
	"relay_device_reset": true, "relay_device_clear": true, "relay_credits_settings": true,
	"relay_checkin_settings": true,
	"relay_probe":            true, "trae_cred_parse": true, "trae_models_import": true,
}

// handleAdminAPI 管理端 API 入口
func (s *Server) handleAdminAPI(w http.ResponseWriter, r *http.Request) {
	// 标记「本次响应来自管理端」：apiErr 据此决定是否附调试堆栈。
	// 没有这一层时，普通用户触发 5xx 也能拿到内部函数名与行号。
	w = markAdminResponse(w)

	route := strings.TrimSpace(r.URL.Query().Get("route"))

	// 公开路由
	switch route {
	case "login":
		s.adminLogin(w, r)
		return
	case "csrf":
		// csrf 供登录页获取 token（无需会话时给新会话）
		if sess, _, ok := s.currentSession(r, "admin"); ok {
			apiOK(w, map[string]any{"token": sess.CSRF})
			return
		}
		// 新建的会话对象必须直接用返回值，不能再走 currentSession 从「请求」里找：
		// Cookie 刚写进响应头，本次请求的 r.Cookie() 里根本没有它，
		// 那样必定读到「会话初始化失败」，登录页拿不到 token，整个登录流程断开。
		sess, id := s.sess.create(0, "", "admin")
		setSessionCookie(w, r, "admin", id)
		apiOK(w, map[string]any{"token": sess.CSRF})
		return
	}

	sess, _, ok := s.currentSession(r, "admin")
	if !ok {
		apiErr(w, "未登录或没有后台权限", 401)
		return
	}
	if !checkCSRF(r, sess) {
		apiErr(w, "CSRF 校验失败，请刷新页面重试", 403)
		return
	}

	switch route {
	case "logout":
		s.sess.del(sessionID(r, "admin"))
		clearSessionCookie(w, r, "admin")
		apiOK(w, map[string]any{})
	case "me":
		apiOK(w, map[string]any{"admin": map[string]any{
			"id": sess.UID, "username": sess.Name,
		}})
	case "dashboard":
		s.adminDashboard(w, r)
	case "users", "user_create", "user_set_level", "user_toggle", "user_reset_pass", "user_sources":
		s.adminUsers(w, r, route, sess)
	case "keys", "key_create", "key_toggle", "key_delete", "key_type_update",
		"key_ds_toggle", "key_rep_toggle", "key_prefer_toggle", "key_batch":
		s.adminKeys(w, r, route, sess)
	case "key_compat_set":
		// 独立处理（见 adminkeycompat.go），不塞进 admincore.go
		s.adminKeyCompatSet(w, r)
	case "logs", "logs_purge", "log_payload":
		s.adminLogs(w, r, route, sess)
	case "balance_adjust", "balance_logs", "key_quotas", "key_quota_set":
		s.adminBilling(w, r, route, sess)
	case "price_list", "price_save", "price_delete", "billing_switch",
		"price_group_save", "price_group_assign", "price_models":
		s.adminPrices(w, r, route, sess)
	case "redeem_create", "redeem_list", "redeem_void":
		s.adminRedeem(w, r, route, sess)
	case "sources", "source_save", "source_delete", "source_toggle", "source_clone":
		s.adminSources(w, r, route, sess)
	case "source_fetch_models", "source_test", "balance", "source_speed_test", "source_probe_thinking":
		s.adminSourceTest(w, r, route, sess)
	case "models", "model_save", "model_toggle":
		s.adminModels(w, r, route, sess)
	case "relay_checkin_save", "relay_checkin_all", "relay_credits_refresh",
		"relay_device_reset", "relay_device_clear", "relay_credits_settings",
		"relay_checkin_settings":
		s.adminRelayAccount(w, r, route, sess)
	case "relay_probe", "trae_cred_parse", "trae_models_import":
		s.adminRelayProbeExtra(w, r, route, sess)
	case "wb_protocols", "wb_fetch_models", "wb_credits", "wb_checkin",
		"wb_login_start", "wb_login_poll", "wb_probe_effort",
		"trae_probe", "trae_credits", "trae_checkin", "trae_rates":
		s.adminRelay(w, r, route, sess)
	case "qoder_pat_login", "qoder_probe", "qoder_credits", "qoder_checkin",
		"qwencode_device_start", "qwencode_device_poll",
		"kiro_device_start", "kiro_device_poll",
		"geminicli_creds_check", "geminicli_probe", "iflow_probe":
		s.adminRelayProviders(w, r, route, sess)
	case "quality_settings", "quality_set", "payload_settings", "payload_set",
		"cdn_settings", "cdn_set", "debug_clear_log", "debug_log":
		s.adminSettingsExt(w, r, route, sess)
	case "repetition_settings", "repetition_set":
		// 复读熔断参数（独立文件 adminrepetition.go）
		if route == "repetition_settings" {
			s.adminRepetitionSettings(w, r)
		} else {
			s.adminRepetitionSet(w, r)
		}
	case "proxy_get", "proxy_save", "mihomo_control", "proxy_nodes", "proxy_node_select":
		s.adminProxy(w, r, route, sess)
	case "relay_sources", "relay_status":
		s.adminRelayList(w, r, route, sess)
	case "register_status", "register_set", "session_settings", "session_set",
		"marketing_settings", "marketing_set", "naming_settings", "naming_set",
		"routing_settings", "routing_set", "debug_status", "debug_set":
		s.adminSettings(w, r, route, sess)
	default:
		apiErr(w, "后台接口尚未迁移到 Go 实现: "+route, 503)
	}
}

// verifyAdminCredential 校验管理员账号密码。
//
// 返回值语义（三者必须严格区分，混用会掩盖故障）：
//   - ok=true            → 认证通过
//   - ok=false, err=nil  → 账号不存在 / 已停用 / 密码不匹配（真正的 401）
//   - err!=nil           → 数据库不可用等基础设施故障（500，且不计失败次数）
//
// 关联：adminLogin（调用方）、password.Verify（哈希校验，自动识别 Argon2id/bcrypt）。
func (s *Server) verifyAdminCredential(r *http.Request, username, pass string) (map[string]any, bool, error) {
	row, qerr := s.App.DB.QueryRow(
		"SELECT id, username, pass_hash FROM admins WHERE username = ? AND enabled = 1 LIMIT 1", username)
	if qerr == mydb.ErrNoRows {
		return nil, false, nil // 账号不存在或已停用，属正常认证失败
	}
	if qerr != nil {
		logErr("admin_login", r, "查询管理员账号失败（数据库不可用）", qerr)
		return nil, false, qerr
	}
	verified, verr := VerifyPassword(strOf(row, "pass_hash"), pass)
	if verr != nil {
		// 哈希串损坏/算法不认识：不泄露细节，按认证失败处理，但留日志便于运维发现脏数据
		logErr("admin_login", r, "管理员密码哈希无法解析", verr)
		return row, false, nil
	}
	return row, verified, nil
}

// adminLogin 管理员登录（admins 表为唯一认证来源，密码 Argon2id）
func (s *Server) adminLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, "仅支持 POST", 405)
		return
	}
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	username := strings.TrimSpace(strOf(body, "username"))
	pass := strOf(body, "password")
	ip := clientIP(r)
	if s.throttleLocked("admin", ip) {
		apiErr(w, "尝试过于频繁，请 15 分钟后再试", 429)
		return
	}
	row, okAuth, authErr := s.verifyAdminCredential(r, username, pass)
	if authErr != nil {
		// 数据库故障必须与「密码错」区分开。
		// 曾经把两者都回 401「用户名或密码错误」，结果一次「服务连错了库」
		// 被伪装成密码错误，排查绕了很久。而且此时不该计失败次数——
		// 数据库挂掉会把所有管理员锁死在限速里。
		apiErr(w, "服务暂时不可用，请稍后重试", 500)
		return
	}
	if !okAuth {
		s.throttleFail("admin", ip)
		apiErr(w, "用户名或密码错误", 401)
		return
	}
	s.throttleClear("admin", ip)

	// 懒迁移：旧 bcrypt 登录成功后升级为 Argon2id
	if !strings.HasPrefix(strOf(row, "pass_hash"), "$argon2id$") {
		if h, herr := HashPassword(pass); herr == nil {
			s.App.DB.Exec("UPDATE admins SET pass_hash = ? WHERE id = ?", h, appInt(row, "id"))
		}
	}

	_, id := s.sess.create(appInt(row, "id"), strOf(row, "username"), "admin")
	setSessionCookie(w, r, "admin", id)
	apiOK(w, map[string]any{"admin": map[string]any{
		"id": appInt(row, "id"), "username": strOf(row, "username"),
	}})
}
