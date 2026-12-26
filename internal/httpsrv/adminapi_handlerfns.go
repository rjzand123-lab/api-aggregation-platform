// 管理端路由的签名适配器（从 adminapi_handlers.go 按职责拆出）。
//
// 表里能直接放 method expression 的都直接放；签名不一致的在这里套一层。
package httpsrv

import "net/http"

// adminCSRFHandler 登录页取 CSRF token。
//
// 有会话就复用，没有就新建一个（并把 Cookie 写进响应）。
// 注意：新建的会话对象必须直接用返回值，不能再走 currentSession 从请求里找
// ——Cookie 刚写进响应头，本次请求的 r.Cookie() 里根本没有它。
func adminCSRFHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	if sess, _, ok := s.currentSession(r, "admin"); ok {
		apiOK(w, map[string]any{"token": sess.CSRF})
		return
	}
	sess, id := s.sess.create(0, "", "admin")
	if id == "" {
		apiErr(w, "会话服务暂不可用", 503)
		return
	}
	setSessionCookie(w, r, "admin", id)
	apiOK(w, map[string]any{"token": sess.CSRF})
}

// adminLogoutHandler 退出登录
func adminLogoutHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	s.sess.del(sessionID(r, "admin"))
	clearSessionCookie(w, r, "admin")
	apiOK(w, map[string]any{})
}

// adminMeHandler 当前管理员身份
func adminMeHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, sess *session) {
	data := map[string]any{"admin": map[string]any{"id": sess.UID, "username": sess.Name}}
	if r.URL.Query().Get("modules") == "1" {
		data["modules"] = s.adminModulesFor(sess, r)
	}
	apiOK(w, data)
}

// adminDebugReportHandler 前端 JS 报错落盘（独立文件 debuglog_client.go）
//
// 签名适配：处理器本身不需要 route 与 sess，套一层即可。
func adminDebugReportHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	s.adminDebugReport(w, r)
}

// adminDebugLogicHandler 前端逻辑异常落盘（接口成功但功能未生效 / 界面失败提示）
func adminDebugLogicHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	s.adminDebugLogic(w, r)
}

// adminModerationHandler 内容安全检测的后台配置与记录（独立文件 moderation_admin.go）
func adminModerationHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, _ *session) {
	s.adminModeration(w, r, route)
}

// adminTicketsHandler 管理端工单（独立文件 admintickets.go）
func adminTicketsHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, sess *session) {
	s.adminTickets(w, r, route, sess)
}

// adminSourceRatingSetBulkHandler 批量保存源评级（独立文件 admincontrib-bulk.go）
func adminSourceRatingSetBulkHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, sess *session) {
	s.adminSourceRatingSetBulk(w, r, contribOperator(sess))
}

// adminProductStockBulkHandler 商品库存批量补货/扣减（独立文件 adminproducts-bulk.go）
func adminProductStockBulkHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	s.adminProductStockBulk(w, r)
}

// adminRepetitionHandler 复读熔断参数（独立文件 adminrepetition.go）
//
// 两条路由共用同一个处理器，按 route 分流到读/写两个函数。
func adminRepetitionHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, _ *session) {
	if route == "repetition_settings" {
		s.adminRepetitionSettings(w, r)
		return
	}
	s.adminRepetitionSet(w, r)
}

// —— 签名适配器：(w, r) 型 ——

func adminLoginHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	s.adminLogin(w, r)
}

func adminTraeLoginCallbackHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	s.adminTraeLoginCallback(w, r)
}

func adminDashboardHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	s.adminDashboard(w, r)
}

func adminKeyCompatSetHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	s.adminKeyCompatSet(w, r)
}

func adminAuditLogsHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session) {
	s.adminAuditLogs(w, r)
}

// —— 签名适配器：(w, r, route) 型 ——

func adminSourceKeyManageHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, _ *session) {
	s.adminSourceKeyManage(w, r, route)
}

func adminUserBindingHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, _ *session) {
	s.adminUserBinding(w, r, route)
}

// adminRBACHandler 角色/权限管理（阶段 7 T7.3，独立文件 adminrbac.go）
func adminRBACHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, sess *session) {
	s.adminRBAC(w, r, route, sess)
}

// adminRiskEventsHandler 风险事件查询（阶段 7 T7.11，独立文件 adminriskevents.go）
//
// 两条路由共用：risk_events 列表 / risk_event_detail 单条，按 route 分流。
func adminRiskEventsHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, _ *session) {
	if route == "risk_event_detail" {
		s.adminRiskEventDetail(w, r)
		return
	}
	s.adminRiskEvents(w, r)
}

// adminAuditOpsHandler 管理操作审计查询（阶段 7 T7.12，独立文件 adminauditops.go）
//
// 两条路由共用：audit_ops 列表 / audit_ops_detail 单条。只读，无删除入口。
func adminAuditOpsHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, _ *session) {
	if route == "audit_ops_detail" {
		s.adminAuditOpsDetail(w, r)
		return
	}
	s.adminAuditOps(w, r)
}
