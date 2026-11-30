// 用户端 API（/api/user.php?route=...）—— 分发入口。
//
// 对齐 PHP api/user.php + api/user-routes/*：
//
//	route 查询参数分发，POST 写操作必须带 X-CSRF-Token，
//	响应统一 {"ok":true,"data":...} / {"ok":false,"error":"..."}
//
// 文件划分（2026-11-28 按职责拆开，原单文件超 240 行死线）：
//
//	userapi_routes.go     —— 三张路由登记表（存在性 / 只读白名单 / 公开路由）
//	userapi_credential.go —— 登录凭据校验
//	本文件                —— 自用模式屏蔽 + 鉴权收口 + route 分发
//
// 新增接口时三处都要动：登记表（userapi_routes.go）、只读白名单（同文件，
// 仅只读接口需要）、本文件的分发 switch。漏哪一处都会出问题，详见
// userapi_routes.go 文件头。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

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

	s.dispatchUserRoute(w, r, route, sess, user)
}

// dispatchUserRoute 已通过鉴权后的 route 分发
//
// 从 handleUserAPI 拆出：前者只做「能不能进来」，这里只做「进来后去哪」。
// 两个职责混在一起时，新增一个 case 就要改动鉴权函数，审阅时容易漏看
// 鉴权部分有没有被意外改动。
func (s *Server) dispatchUserRoute(w http.ResponseWriter, r *http.Request, route string, sess *session, user map[string]any) {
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
		"key_prefer_toggle", "key_tiers_update", "key_delete", "key_quota", "key_limit_update":
		s.userKeys(w, r, route, sess, user)

	case "models", "sources":
		s.userSourcesList(w, r, route, sess, user)

	case "model_prices":
		// 模型价格（按登录用户等级算实际单价，2026-11-27）
		s.userModelPrices(w, r, user)

	case "logs":
		// 请求日志：只能看自己密钥产生的记录（userlogs.go）
		s.userLogs(w, r, sess)

	case "log_payload":
		// 单条载荷：先校验归属再读盘（userlogpayload.go）
		s.userLogPayload(w, r, sess)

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
