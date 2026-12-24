// 用户端路由的签名适配器与写方法收口（从 userapi_handlers.go 按职责拆出）。
//
// 拆开理由：userapi_handlers.go 是纯数据登记（表），本文件是配套的
// 函数实现。两者修改频率不同——加接口只动表，适配器几乎不动。
package httpsrv

import "net/http"

// requireWriteMethodRO 写路由必须 POST；只读性由单条路由直接给出。
//
// 与 requireWriteMethod（adminapi.go，按 map 查）同语义，但用户端
// 已把 ro 内联进 userHandlers，不再单独维护一份白名单 map——
// 少一张表就少一处漂移。
func requireWriteMethodRO(w http.ResponseWriter, r *http.Request, readOnly bool) bool {
	if r.Method == http.MethodPost {
		return true
	}
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && readOnly {
		return true
	}
	apiErr(w, "该接口仅支持 POST", 405)
	return false
}

// —— 签名适配器：处理器签名与 userRouteHandler 不一致时套一层 ——

// userPublicHandler 公开路由（login / register / register_status）
func userPublicHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, _ *session, _ map[string]any) {
	s.userPublicRoute(w, r, route)
}

// userAlipayCatalogHandler 支付宝公开模型/厂商目录（用户端只读）
func userAlipayCatalogHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, sess *session, _ map[string]any) {
	s.alipayCatalog(w, r, route, sess)
}

// userLogoutHandler 退出登录（销毁会话 + 清 Cookie）
func userLogoutHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, _ map[string]any) {
	s.sess.del(sessionID(r, "user"))
	clearSessionCookie(w, r, "user")
	apiOK(w, map[string]any{})
}

// userLoginLogsHandler 个人中心登录日志（只看自己）
func userLoginLogsHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, sess *session, _ map[string]any) {
	s.userLoginLogs(w, r, sess)
}

// userCSRFHandler 下发当前会话的 CSRF token
func userCSRFHandler(_ *Server, w http.ResponseWriter, _ *http.Request, _ string, sess *session, _ map[string]any) {
	apiOK(w, map[string]any{"token": sess.CSRF})
}

func userDocsHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, _ map[string]any) {
	s.userDocs(w, r)
}

func userModelPricesHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, user map[string]any) {
	s.userModelPrices(w, r, user)
}

// userDebugStatusHandler 用户端调试开关（只读）
func userDebugStatusHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, _ map[string]any) {
	s.userDebugStatus(w, r)
}

// userDebugLogicHandler 用户端前端逻辑异常上报
func userDebugLogicHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, _ map[string]any) {
	s.userDebugLogic(w, r)
}

// userDebugReportHandler 用户端前端 JS 运行时异常上报
func userDebugReportHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, _ map[string]any) {
	s.userDebugReport(w, r)
}

func userLogsHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, sess *session, _ map[string]any) {
	s.userLogs(w, r, sess)
}

func userLogPayloadHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, sess *session, _ map[string]any) {
	s.userLogPayload(w, r, sess)
}

// userTicketsHandler 用户端工单与 API 暂停通知（独立文件 usertickets.go）
func userTicketsHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, _ *session, user map[string]any) {
	s.userTickets(w, r, route, user)
}

// userGrantsHandler 「我的额度包」（只读）
func userGrantsHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, sess *session, user map[string]any) {
	s.userGrants(w, r, sess, user)
}

func userContribHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, _ *session, user map[string]any) {
	s.userContrib(w, r, route, user)
}

func userRelayAccountHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, _ *session, user map[string]any) {
	s.userRelayAccount(w, r, route, appInt(user, "id"))
}

func userRelayRouteHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, _ *session, user map[string]any) {
	s.userRelayRoute(w, r, route, appInt(user, "id"))
}
