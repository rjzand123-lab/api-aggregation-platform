// 用户端：站内公告（2026-12-06）。
//
// 两条路由：
//   user_announcements     ro: true   当前生效公告 + 该用户的已读状态
//   user_announcement_ack  写         标记某条已读
//
// ## 已读为什么按用户 + 公告 id 记
//
// 公告是「对所有人说的话」，但「看没看过」是每个人的事。
// 存 announcement:ack:<id>:<uid> 让每条公告独立计已读：
// 新公告不会因为旧公告已读而被跳过。
//
// ## 为什么 Redis 不可用时降级为「都算未读」
//
// 反过来（都算已读）会让用户永远看不到公告——那比多弹一次严重得多。
// 未读最多是重复打扰，漏读是信息丢失。
package httpsrv

import (
	"net/http"
	"strconv"
)

// announcementAckTTL 已读标记保留时长
//
// 一年：公告不像消息那样需要永久留痕，但也不能太短——
// 用户一年内重新登录仍不该重弹。
const announcementAckTTL = 365 * 24 * 60 * 60

// announcementAckKey Redis 键
func announcementAckKey(aid, uid int) string {
	return "announcement:ack:" + strconv.Itoa(aid) + ":" + strconv.Itoa(uid)
}

// userAnnouncementsHandler user_announcements 路由适配器
func userAnnouncementsHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, user map[string]any) {
	s.userAnnouncements(w, r, appInt(user, "id"))
}

// userAnnouncementAckHandler user_announcement_ack 路由适配器
func userAnnouncementAckHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, user map[string]any) {
	s.userAnnouncementAck(w, r, appInt(user, "id"))
}

// userAnnouncementHistoryHandler user_announcement_history 路由适配器
//
// 通知中心（铃铛）用：返回历史全部公告（含已过期），带已读状态。
func userAnnouncementHistoryHandler(s *Server, w http.ResponseWriter, r *http.Request, _ string, _ *session, user map[string]any) {
	s.userAnnouncementHistory(w, r, appInt(user, "id"))
}

// userAnnouncementHistory 通知中心列表
//
// 与 userAnnouncements 的差别：那个只回「当前生效中」的（用于弹窗与横幅），
// 这个回历史全部（用于铃铛面板）。两者的已读判定共用同一套 Redis 键，
// 所以在一处点掉，另一处也同步显示已读。
func (s *Server) userAnnouncementHistory(w http.ResponseWriter, r *http.Request, uid int) {
	list, err := s.App.AnnouncementHistoryCached()
	if err != nil {
		// 通知中心拉不到数据时回空列表而非报错：铃铛面板显示「暂无通知」
		// 比弹一个红色错误合理
		apiOK(w, map[string]any{"items": []any{}, "unread": 0})
		return
	}
	items := make([]map[string]any, 0, len(list))
	unread := 0
	for _, x := range list {
		acked := s.announcementAcked(x.ID, uid)
		if !acked {
			unread++
		}
		items = append(items, map[string]any{
			"id":          x.ID,
			"title":       x.Title,
			"content":     x.Content,
			"level":       x.Level,
			"require_ack": x.RequireAck,
			"created_at":  x.CreatedAt,
			"acked":       acked,
		})
	}
	apiOK(w, map[string]any{"items": items, "unread": unread})
}

// userAnnouncements 当前生效公告 + 已读状态
func (s *Server) userAnnouncements(w http.ResponseWriter, r *http.Request, uid int) {
	list, err := s.App.AnnouncementsActiveCached()
	if err != nil {
		// 公告不是关键路径：查询失败回空列表，前端安静地不显示，
		// 不弹错误——那比不显示公告更让人困惑
		apiOK(w, map[string]any{"items": []any{}})
		return
	}
	items := make([]map[string]any, 0, len(list))
	for _, x := range list {
		items = append(items, map[string]any{
			"id":          x.ID,
			"title":       x.Title,
			"content":     x.Content,
			"level":       x.Level,
			"require_ack": x.RequireAck,
			"created_at":  x.CreatedAt,
			"acked":       s.announcementAcked(x.ID, uid),
		})
	}
	apiOK(w, map[string]any{"items": items})
}

// userAnnouncementAck 标记一条公告已读
//
// body: {id: 12}
func (s *Server) userAnnouncementAck(w http.ResponseWriter, r *http.Request, uid int) {
	if r.Method != http.MethodPost {
		apiErr(w, "仅支持 POST", 405)
		return
	}
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	aid := appInt(body, "id")
	if uid <= 0 || aid <= 0 {
		// 参数不全回成功：前端据此不再重试。
		// 回错误会让它以为失败并重试，而重试永远失败。
		apiOK(w, map[string]any{"ok": true})
		return
	}
	if s.App != nil && s.App.Redis != nil {
		_ = s.App.Redis.SetEX(announcementAckKey(aid, uid), announcementAckTTL, "1")
	}
	apiOK(w, map[string]any{"ok": true})
}

// announcementAcked 该用户是否已读某条公告
//
// Redis 不可用时返回 false（都算未读）：漏读是信息丢失，
// 重复打扰只是烦人，两害相权取轻。
func (s *Server) announcementAcked(aid, uid int) bool {
	if s.App == nil || s.App.Redis == nil || uid <= 0 {
		return false
	}
	v, err := s.App.Redis.Get(announcementAckKey(aid, uid))
	if err != nil {
		return false
	}
	return v == "1"
}
