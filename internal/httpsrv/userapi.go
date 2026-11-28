// 用户端 API（/api/user.php?route=...）。
//
// 对齐 PHP api/user.php + api/user-routes/*：
//
//	route 查询参数分发，POST 写操作必须带 X-CSRF-Token，
//	响应统一 {"ok":true,"data":...} / {"ok":false,"error":"..."}
package httpsrv

import (
	"net/http"
	"strings"
	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
)

// userRoutes 用户端路由表（**接口是否存在**的总登记）
//
// ⚠ 新增用户端接口必须同时登三处，缺任何一处都会出问题：
//
//	① 本表            —— 漏登 → 404「未知接口」（接口写好了却调不到）
//	② userReadOnlyRoutes —— 只读接口漏登 → GET 被 405「仅支持 POST」
//	③ handleUserAPI 的 switch —— 漏登 → 200 但什么都不做（静默失败）
//
// 2026-11-27 踩过：新增 model_prices 时只登了 ②③，漏了本表，
// 结果接口 404，排查时容易误判成「服务没重启 / 编译没生效」。
// ②③ 只管「方法是否允许」「怎么处理」，**不负责接口是否存在**。
var userRoutes = map[string]bool{
	"logout": true, "csrf": true, "me": true, "overview": true,
	"keys": true, "key_create": true, "key_toggle": true, "key_ds_toggle": true, "key_compat_set": true,
	"key_rep_toggle": true, "key_prefer_toggle": true, "key_tiers_update": true, "key_delete": true,
	"models": true, "sources": true,
	"source_save": true, "source_toggle": true, "source_delete": true,
	"source_fetch_models": true, "source_test": true, "source_speed_test": true, "balance": true,
	"wallet": true, "wallet_day": true, "wallet_redeem": true, "key_quota": true,
	"checkin_status": true, "checkin": true,
	// 我的额度包（只读）：用户自查「哪些档位是额度给的、还剩多少、何时到期」
	"grants": true, "contrib_submit": true, "contrib_list": true,
	// 反代渠道账号操作（2026-11-26）：用户可建自己的反代源后，需要签到/积分/
	// 设备指纹/探测这些能力。全部经 relaySourceForUser 校验「只能操作自己的源」，
	// 详见 internal/httpsrv/relay-owner.go。
	"relay_checkin_save": true, "relay_checkin_all": true, "relay_credits_refresh": true,
	"relay_device_reset": true, "relay_device_clear": true, "relay_device_get": true,
	"trae_probe": true, "trae_credits": true, "trae_checkin": true, "trae_rates": true,
	"trae_cred_parse": true, "trae_models_import": true, "relay_probe": true,
	"wb_protocols": true, "wb_fetch_models": true, "wb_credits": true, "wb_checkin": true,
	"trae_login_start": true, "trae_login_poll": true, "trae_login_complete": true,
	"wb_login_start": true, "wb_login_poll": true, "wb_probe_effort": true,
	// 用户文档：等级结算机制 + 错误码解释（登录后才可访问）
	"docs": true,
	// 模型价格（2026-11-27）：按登录用户等级算实际单价。
	//
	// **这张表是路由总登记**，漏登会直接落到「未知接口」404——
	// 与只读白名单是两回事：那个只管「允不允许 GET」，不负责「接口是否存在」。
	// 两处都要登，缺一处就是「接口明明写好了却 404」。
	"model_prices": true,
	// 请求日志（2026-11-28）：用户自查自己的请求落在哪个源/密钥上。
	// 隔离靠 client_keys.user_id，详见 userlogs.go 的安全边界说明。
	"logs": true,
}


// userReadOnlyRoutes 用户端只读路由白名单（允许 GET/HEAD）。
//
// 与 adminReadOnlyRoutes 同一套收口思路：写路由必须 POST，
// 未登记的默认按写路由处理（更严格），避免 GET 绕过 CSRF。
var userReadOnlyRoutes = map[string]bool{
	"csrf": true, "me": true, "overview": true,
	"keys": true, "models": true, "sources": true, "balance": true,
	"wallet": true, "wallet_day": true, "checkin_status": true, "grants": true, "contrib_list": true,
	// 反代只读：探测/查积分/查协议（不写任何数据）
	"trae_probe": true, "trae_credits": true, "trae_rates": true, "trae_cred_parse": true,
	"relay_probe": true, "wb_protocols": true, "wb_fetch_models": true, "wb_credits": true,
	"relay_device_get": true,
	"docs": true,
	// 模型价格：纯只读查询（前端 model-price.js 用 GET）
	"model_prices": true,
	// 请求日志：纯只读查询
	"logs": true,
}


// publicUserRoutes 无需登录的路由
var publicUserRoutes = map[string]bool{
	"login": true, "register": true, "register_status": true,
}


// handleUserAPI 用户端 API 入口
func (s *Server) handleUserAPI(w http.ResponseWriter, r *http.Request) {
	route := strings.TrimSpace(r.URL.Query().Get("route"))

	// 自用模式：被下线的功能一律 404（2026-11-23）
	//
	// 必须放在**任何鉴权判断之前**：这样未登录探测与已登录调用得到的
	// 都是同一个 404，不会因为「未登录返回 401、已登录返回 200」而让人
	// 推断出「这个接口存在，只是需要登录」。
	//
	// 用 404 而非 403：403 表示「存在但无权」，等于承认余额/注册体系还在。
	// 注意不能走 apiErr：它会把 404 改写成 400（见 apiErr 注释），而 400
	// 意味着「参数不对、接口还在」，同样露端倪。这里直接写 404。
	if s.selfUseShrink(r) && app.SelfUseHidesRoute(route) {
		writeJSON(w, 404, errBody{OK: false, Error: "未知接口: " + route})
		return
	}

	// 公开路由
	if publicUserRoutes[route] {
		s.userPublicRoute(w, r, route)
		return
	}
	if !userRoutes[route] {
		// 与自用模式隐藏路由**同形状**：两者必须完全一致，否则探测者能
		// 用「哪个返回 400、哪个返回 404」区分出「被隐藏的旧接口」。
		writeJSON(w, 404, errBody{OK: false, Error: "未知接口: " + route})
		return
	}

	sess, _, ok := s.currentSession(r, "user")
	if !ok {
		apiErr(w, "未登录", 401)
		return
	}
	// 方法收口：写路由必须 POST（只读白名单除外），杜绝 GET 绕过 CSRF
	if !requireWriteMethod(w, r, route, userReadOnlyRoutes) {
		return
	}
	// 写操作必须校验 CSRF
	if !checkCSRF(r, sess) {
		apiErr(w, "CSRF 校验失败，请刷新页面重试", 403)
		return
	}

	user, err := s.App.UserByID(sess.UID)
	if err != nil || user == nil {
		apiErr(w, "账号已失效，请重新登录", 401)
		return
	}

	switch route {
	case "logout":
		s.sess.del(sessionID(r, "user"))
		clearSessionCookie(w, r, "user")
		apiOK(w, map[string]any{})

	case "csrf":
		apiOK(w, map[string]any{"token": sess.CSRF})

	case "me", "overview":
		s.userProfile(w, r, route, sess, user)

	case "docs":
		s.userDocs(w, r)

	case "keys", "key_create", "key_toggle", "key_ds_toggle", "key_compat_set", "key_rep_toggle",
		"key_prefer_toggle", "key_tiers_update", "key_delete", "key_quota":
		s.userKeys(w, r, route, sess, user)

	case "models", "sources":
		s.userSourcesList(w, r, route, sess, user)

	case "model_prices":
		// 模型价格（按登录用户等级算实际单价，2026-11-27）
		s.userModelPrices(w, r, user)

	case "logs":
		// 请求日志：只能看自己密钥产生的记录（userlogs.go）
		s.userLogs(w, r, sess)

	case "source_save", "source_toggle", "source_delete":
		s.userSourceManage(w, r, route, sess, user)

	case "source_fetch_models", "source_test", "source_speed_test", "balance":
		s.userSourceProbe(w, r, route, sess, user)

	case "wallet", "wallet_day", "wallet_redeem", "checkin_status", "checkin":
		s.userWallet(w, r, route, sess, user)

	case "grants":
		s.userGrants(w, r, sess, user)

	// 贡献上游（用户贡献自己的免费/限量渠道，换取免费调用或额度包）
	case "contrib_submit", "contrib_list":
		s.userContrib(w, r, route, user)

	// 反代渠道账号操作（用户可建自己的反代源后开放）
	//
	// 全部走 userRelayAccount / userRelayRoute，内部以当前登录用户 ID 做归属校验：
	// 用户只能操作 user_id = 自己的源，碰不到别人的源，也碰不到管理端全局源。
	case "relay_checkin_save", "relay_checkin_all", "relay_credits_refresh",
		"relay_device_reset", "relay_device_clear", "relay_device_get":
		s.userRelayAccount(w, r, route, appInt(user, "id"))

	case "trae_probe", "trae_credits", "trae_checkin", "trae_rates",
		"trae_cred_parse", "trae_models_import", "relay_probe",
		"wb_protocols", "wb_fetch_models", "wb_credits", "wb_checkin",
		"trae_login_start", "trae_login_poll", "trae_login_complete",
		"wb_login_start", "wb_login_poll", "wb_probe_effort":
		s.userRelayRoute(w, r, route, appInt(user, "id"))

	default:
		apiErr(w, "接口尚未迁移到 Go 实现: "+route, 503)
	}
}


// userPublicRoute 公开路由（登录/注册）
// verifyUserCredential 校验用户账号密码。
//
// 返回值语义与 verifyAdminCredential 一致（管理端/用户端各留一份，避免跨文件耦合）：
//   - ok=true            → 认证通过
//   - ok=false, err=nil  → 账号不存在 / 已停用 / 密码不匹配（真正的 401）
//   - err!=nil           → 数据库不可用等基础设施故障（500，且不计失败次数）
//
// 关联：userPublicRoute 的 login 分支、password.Verify（Argon2id/bcrypt 自动识别）。
func (s *Server) verifyUserCredential(r *http.Request, username, pass string) (map[string]any, bool, error) {
	row, qerr := s.App.DB.QueryRow(
		"SELECT id, username, pass_hash, level, enabled FROM users WHERE username = ? LIMIT 1", username)
	if qerr == mydb.ErrNoRows {
		return nil, false, nil
	}
	if qerr != nil {
		logErr("user_login", r, "查询用户账号失败（数据库不可用）", qerr)
		return nil, false, qerr
	}
	if appInt(row, "enabled") != 1 {
		return row, false, nil // 已停用按认证失败处理，不暴露「账号存在但被禁用」
	}
	verified, verr := VerifyPassword(strOf(row, "pass_hash"), pass)
	if verr != nil {
		logErr("user_login", r, "用户密码哈希无法解析", verr)
		return row, false, nil
	}
	return row, verified, nil
}
