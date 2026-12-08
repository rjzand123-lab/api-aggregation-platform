// 用户端工单与「API 暂停」通知（2026-12-09）。
//
// 路由（见 userapi_handlers.go）：
//
//	tickets            我的工单列表（只读）
//	ticket_create      新建工单（申诉/其他）
//	ticket_get         单张工单 + 全部消息（只能看自己的）
//	ticket_reply       追加消息
//	moderation_notice  当前 API 暂停状态 + 最近一张工单（概览页弹窗用）
package httpsrv

import "net/http"

// userTickets 用户端工单路由分发
func (s *Server) userTickets(w http.ResponseWriter, r *http.Request, route string, user map[string]any) {
	uid := appInt(user, "id")
	switch route {
	case "tickets":
		apiOK(w, map[string]any{"tickets": s.App.TicketListByUser(uid, 100)})

	case "ticket_create":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		// 关联的违规请求由服务端回填：用户看不到也不需要知道路径，
		// 但管理员在工单详情里要能一键打开「当时那条请求」。
		ref := ""
		if ban := s.App.APIBanOf(uid); ban != nil {
			ref = ban.ModerationRef
		}
		id, msg := s.App.TicketCreate(uid, strOf(user, "username"),
			strOf(body, "subject"), strOf(body, "category"), strOf(body, "content"), ref)
		if msg != "" {
			apiErr(w, msg, 400)
			return
		}
		apiOK(w, map[string]any{"id": id})

	case "ticket_get":
		id := appInt(map[string]any{"v": r.URL.Query().Get("id")}, "v")
		t, msgs, ok := s.App.TicketGet(id, uid)
		if !ok {
			apiErr(w, "工单不存在或无权查看", 404)
			return
		}
		apiOK(w, map[string]any{"ticket": t, "messages": msgs})

	case "ticket_reply":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		ok, msg := s.App.TicketReply(appInt(body, "id"), uid,
			strOf(user, "username"), false, strOf(body, "content"))
		if !ok {
			apiErr(w, msg, 400)
			return
		}
		apiOK(w, map[string]any{})

	case "moderation_notice":
		s.userModerationNotice(w, uid)
	}
}

// userModerationNotice 概览页「站内信」：当前 API 暂停原因 + 最近工单进度
func (s *Server) userModerationNotice(w http.ResponseWriter, uid int) {
	ban := s.App.APIBanOf(uid)
	out := map[string]any{"active": ban != nil}
	if ban != nil {
		out["reason"] = ban.Reason
		out["detail"] = ban.Detail
		out["ref"] = ban.ModerationRef
		out["created_at"] = ban.CreatedAt
	}
	// 最近一张工单：让用户知道「已经提交了、处理到哪一步」，
	// 避免重复提交同一件事。
	list := s.App.TicketListByUser(uid, 1)
	if len(list) > 0 {
		out["latest_ticket"] = list[0]
	}
	apiOK(w, out)
}
