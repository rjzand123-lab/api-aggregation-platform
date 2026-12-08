// 管理端工单路由（2026-12-09）。
//
//	tickets       工单列表（可按状态过滤）+ 各状态计数
//	ticket_get    单张工单 + 消息 + 当前 API 暂停状态
//	ticket_reply  管理员回复
//	ticket_close  关闭工单
//	ticket_unban  解除该用户的 API 权限暂停
//	ticket_complete 处理完成（解除暂停 + 关闭工单，一步到位）
//
// 管理员在工单详情里能直接打开「对应请求」：tickets.moderation_ref 指向
// 违规留证的请求体文件，前端复用内容安全页的查看弹窗。
package httpsrv

import (
	"net/http"

	"aiapigo/internal/app"
)

func (s *Server) adminTickets(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "tickets":
		status := r.URL.Query().Get("status")
		if status != app.TicketOpen && status != app.TicketProcessing && status != app.TicketClosed {
			status = ""
		}
		counts := map[string]int{}
		if rows, err := s.App.DB.Query("SELECT status, COUNT(*) c FROM tickets GROUP BY status"); err == nil {
			for _, row := range rows {
				counts[strOf(row, "status")] = intOfAny(row, "c")
			}
		}
		apiOK(w, map[string]any{
			"tickets": s.App.TicketListAll(status, 300),
			"counts":  counts,
		})

	case "ticket_get":
		id := appInt(map[string]any{"v": r.URL.Query().Get("id")}, "v")
		t, msgs, ok := s.App.TicketGet(id, 0)
		if !ok {
			apiErr(w, "工单不存在", 404)
			return
		}
		out := map[string]any{"ticket": t, "messages": msgs}
		if ban := s.App.APIBanOf(intOfAny(t, "user_id")); ban != nil {
			out["ban"] = ban
		}
		apiOK(w, out)

	case "ticket_reply":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		ok, msg := s.App.TicketReply(appInt(body, "id"), sess.UID, sess.Name, true, strOf(body, "content"))
		if !ok {
			apiErr(w, msg, 400)
			return
		}
		apiOK(w, map[string]any{})

	case "ticket_close":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		if !s.App.TicketClose(appInt(body, "id")) {
			apiErr(w, "工单不存在", 404)
			return
		}
		apiOK(w, map[string]any{})

	case "ticket_unban":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		id := appInt(body, "id")
		t, _, ok := s.App.TicketGet(id, 0)
		if !ok {
			apiErr(w, "工单不存在", 404)
			return
		}
		uid := intOfAny(t, "user_id")
		if !s.App.APIBanLift(uid, sess.Name) {
			apiErr(w, "该用户当前没有生效的 API 暂停", 400)
			return
		}
		// 在工单里留一条系统消息：以后回看能知道「是谁、什么时候解的」。
		s.App.TicketReply(id, 0, "系统", true, "管理员已解除该账号的 API 权限暂停。")
		apiOK(w, map[string]any{})

	case "ticket_complete":
		// 一步做完「解除暂停 + 关单」。
		//
		// 为什么需要它：解除暂停和关闭工单原来是两个按钮，管理员很容易只关
		// 单忘解封（2026-12-09 实测就出现了：工单已关闭、账号仍暂停、客户端
		// 继续被拒）。这条路由把两件事绑成一次操作，并把动作记录写进工单。
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		id := appInt(body, "id")
		t, _, ok := s.App.TicketGet(id, 0)
		if !ok {
			apiErr(w, "工单不存在", 404)
			return
		}
		uid := intOfAny(t, "user_id")
		lifted := s.App.APIBanLift(uid, sess.Name)
		note := "工单已标记为处理完成。"
		if lifted {
			note = "管理员已解除该账号的 API 权限暂停，并把工单标记为处理完成。"
		}
		// 顺序必须是「先留痕、后关单」：TicketReply 会把状态推回处理中，
		// 反过来写就等于刚关掉又被自己的留痕消息打开。
		s.App.TicketReply(id, 0, "系统", true, note)
		if !s.App.TicketClose(id) {
			apiErr(w, "工单不存在", 404)
			return
		}
		apiOK(w, map[string]any{"lifted": lifted})
	}
}
