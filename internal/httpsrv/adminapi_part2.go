// 本文件由 adminapi.go 按职责拆分而来（原文件超 200 行硬上限）。
//
// 豁免声明：当前 212 行（目标线 200 / 死线 240）。
//
// 为什么不拆：文件主体是 handleAdminAPI 这一个路由分发 switch（约 187 行），
// 拆文件只能把 import 与另一个小函数搬走，switch 本身无法按「职责」切分
// ——它是单一职责（把 route 映射到处理器），切开会变成两段各判一半 route 的
// switch，反而增加「新路由该加在哪一半」的认知负担。
//
// 真正的解法是「按业务域拆成多个 dispatch 函数」（如 adminDispatchSources
// / adminDispatchRelay），但那是一次涉及全部 100+ 路由的重构，
// 不适合夹在功能改动里做。届时本豁免可一并撤销。
package httpsrv

import (
	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
	"net/http"
	"strings"
)

// handleAdminAPI 管理端 API 入口
func (s *Server) handleAdminAPI(w http.ResponseWriter, r *http.Request) {
	// 标记「本次响应来自管理端」：apiErr 据此决定是否附调试堆栈。
	// 没有这一层时，普通用户触发 5xx 也能拿到内部函数名与行号。
	w = markAdminResponse(w)

	route := strings.TrimSpace(r.URL.Query().Get("route"))

	// 逻辑错误探针：调试开启时嗅探「200 但功能没生效」的响应
	// （ok=false / 带 error 字段 / 主数据为空），见 debugprobe.go。
	// 必须在 markAdminResponse 之后：探针靠这个标记判定「是管理端在看」。
	if probeW, done := s.debugProbeWrap(w, r, route); probeW != w {
		defer done()
		w = probeW
	}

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
	case "trae_login_callback":
		// Trae 扫码登录的回调页（2026-11-25）
		//
		// 必须在鉴权与 CSRF 之前处理：这是**用户手机/浏览器扫码后被跳转**
		// 过来的地址，既没有管理端会话 Cookie，也不可能带 X-CSRF-Token。
		// 若走正常分支会直接 401，扫码流程永远接不上。
		//
		// 安全性由 state 保证：state 是我们用 crypto/rand 生成、仅存于 Redis
		// 的一次性随机串（TTL 10 分钟）。伪造者必须猜中它才能往会话里塞 code，
		// 而即便塞进去，换 token 也需要我们持有的 PKCE verifier——拿不到。
		s.adminTraeLoginCallback(w, r)
		return
	}

	sess, _, ok := s.currentSession(r, "admin")
	if !ok {
		apiErr(w, "未登录或没有后台权限", 401)
		return
	}
	// 自用模式：纯付费运营相关的管理端接口一律 404（2026-11-23）
	//
	// 放在鉴权之后：管理端未登录本来就 401，这里只管「已登录但功能已下线」。
	// 与用户端同口径用 404，避免暴露「原本有财务/卡密模块」。
	// 不走 apiErr：它会把 404 改写成 400，而 400 意味着「接口还在、参数不对」。
	if s.selfUseShrink(r) && app.SelfUseHidesAdminRoute(route) {
		writeJSON(w, 404, errBody{OK: false, Error: "未知接口: " + route})
		return
	}
	// 方法收口：写路由必须 POST（只读白名单除外），杜绝 GET 绕过 CSRF
	if !requireWriteMethod(w, r, route, adminReadOnlyRoutes) {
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
	case "users", "user_create", "user_set_level", "user_toggle", "user_reset_pass", "user_sources", "user_batch":
		s.adminUsers(w, r, route, sess)
	case "user_grant_get", "user_grant_add", "user_grant_save", "user_grant_reset", "user_grant_del", "user_grant_usage":
		s.adminUserGrant(w, r, route, sess)
	case "keys", "key_create", "key_toggle", "key_delete", "key_type_update",
		"key_ds_toggle", "key_rep_toggle", "key_prefer_toggle", "key_batch",
		"key_limit_update":
		s.adminKeys(w, r, route, sess)
	case "key_compat_set":
		// 独立处理（见 adminkeycompat.go），不塞进 admincore.go
		s.adminKeyCompatSet(w, r)
	case "logs", "logs_purge", "log_payload":
		s.adminLogs(w, r, route, sess)
	case "balance_adjust", "balance_logs", "key_quotas", "key_quota_set", "balance_convert":
		s.adminBilling(w, r, route, sess)
	case "audit_logs":
		s.adminAuditLogs(w, r)
	case "price_list", "price_save", "price_delete", "billing_switch",
		"price_group_save", "price_group_assign", "price_models":
		s.adminPrices(w, r, route, sess)
	case "redeem_create", "redeem_list", "redeem_void", "redeem_delete":
		s.adminRedeem(w, r, route, sess)
	case "sources", "source_save", "source_delete", "source_toggle", "source_clone":
		s.adminSources(w, r, route, sess)
	case "source_fetch_models", "source_test", "source_key_test", "balance", "source_speed_test", "source_probe_thinking",
		"source_probe_input_budget":
		s.adminSourceTest(w, r, route, sess)
	case "source_key_list", "source_key_toggle", "source_keys_toggle_all":
		s.adminSourceKeyManage(w, r, route)
	case "models", "model_save", "model_toggle":
		s.adminModels(w, r, route, sess)
	case "relay_checkin_save", "relay_checkin_all", "relay_credits_refresh",
		"relay_device_reset", "relay_device_clear", "relay_device_get",
		"relay_credits_settings", "relay_checkin_settings":
		s.adminRelayAccount(w, r, route, sess)
	case "relay_probe", "trae_cred_parse", "trae_models_import":
		s.adminRelayProbeExtra(w, r, route, sess)
	case "wb_protocols", "wb_fetch_models", "wb_credits", "wb_checkin",
		"wb_login_start", "wb_login_poll", "wb_probe_effort",
		"trae_probe", "trae_credits", "trae_checkin", "trae_rates",
		"trae_test_account",
		// Trae 扫码登录（2026-11-26）：发起与轮询都走 adminRelay 分发。
		// 漏登记这里会落到 default 的「未知接口」——白名单（adminapi.go 的
		// adminReadOnlyRoutes/adminWriteRoutes）只负责鉴权与方法收口，
		// **真正的分发在这张 switch 表**，两处都要登记。
		"trae_login_start", "trae_login_poll", "trae_login_complete":
		s.adminRelay(w, r, route, sess)
	case "qoder_pat_login", "qoder_probe", "qoder_credits", "qoder_checkin",
		"qwencode_device_start", "qwencode_device_poll",
		"kiro_device_start", "kiro_device_poll",
		"geminicli_creds_check", "geminicli_probe", "iflow_probe",
		"doubao_creds_check", "doubao_probe":
		s.adminRelayProviders(w, r, route, sess)
	case "rpm_settings", "rpm_set":
		s.adminSettingsExt(w, r, route, sess)
	case "quality_settings", "quality_set", "payload_settings", "payload_set",
		"cdn_settings", "cdn_set", "debug_clear_log", "debug_log",
		"log_retention_settings", "log_retention_set", "log_purge_now",
		// 节假日半价（2026-11-27）：adminSettingsExt 里有对应分支，
		// 但这里漏登记，于是请求落到 default 的「未知接口: holiday_settings」（404）。
		// 白名单（adminapi.go 的 adminReadOnlyRoutes）只负责鉴权与方法收口，
		// **真正的分发是这张 switch 表**——两处都要登记，漏一处就 404。
		"holiday_settings", "holiday_set":
		s.adminSettingsExt(w, r, route, sess)
	case "contrib_list", "contrib_approve", "contrib_reject",
		"source_rating_list", "source_rating_set":
		s.adminContrib(w, r, route, sess)
	case "source_rating_set_bulk":
		// 批量保存评级（2026-11-27，独立文件 admincontrib-bulk.go）
		s.adminSourceRatingSetBulk(w, r, contribOperator(sess))
	case "user_bindings", "user_binding_del", "user_binding_add":
		// 用户绑定的上游密钥：查看/解绑/手工绑定（独立文件 admin-user-binding.go）
		s.adminUserBinding(w, r, route)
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
		"routing_settings", "routing_set", "self_use_set", "debug_status", "debug_set":
		s.adminSettings(w, r, route, sess)
	default:
		// 自用模式隐藏的管理端路由也走这里：与「真的不存在」同形状。
		//
		// 原来这里回 503「尚未迁移到 Go 实现」，而自用模式的隐藏路由回 404——
		// 两者状态码不同，探测者能据此区分「被隐藏的旧接口」。现在统一成
		// 同一个 404 + 同一句文案，无法区分。
		writeJSON(w, 404, errBody{OK: false, Error: "未知接口: " + route})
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
