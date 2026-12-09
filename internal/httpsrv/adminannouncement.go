// 后台：站内公告管理（2026-12-06）。
//
// 三条路由：
//
//	announcement_list   ro: true   列出全部（含下架与未生效的）
//	announcement_save   写         新建或更新
//	announcement_delete 写         删除
//
// ## 为什么 list 要含未生效的
//
// 管理员需要看到「我排了 12 月 10 日生效的公告」并确认它还在队列里。
// 只回生效中的，会让定时公告在生效前完全不可见，管理员会以为没保存成功。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminAnnouncementHandler 路由分发
func adminAnnouncementHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "announcement_list":
		s.adminAnnouncementList(w, r)
	case "announcement_save":
		s.adminAnnouncementSave(w, r)
	case "announcement_delete":
		s.adminAnnouncementDelete(w, r)
	}
}

// adminAnnouncementList 列出全部公告
func (s *Server) adminAnnouncementList(w http.ResponseWriter, r *http.Request) {
	list, err := s.App.AnnouncementList()
	if err != nil {
		apiErr(w, "查询失败", 500)
		return
	}
	items := make([]map[string]any, 0, len(list))
	for _, x := range list {
		items = append(items, map[string]any{
			"id":          x.ID,
			"title":       x.Title,
			"content":     x.Content,
			"level":       x.Level,
			"enabled":     x.Enabled,
			"require_ack": x.RequireAck,
			"start_at":    x.StartAt,
			"end_at":      x.EndAt,
			"created_at":  x.CreatedAt,
		})
	}
	apiOK(w, map[string]any{
		"items": items,
		"levels": []map[string]any{
			{"v": app.AnnounceLevelInfo, "name": "普通"},
			{"v": app.AnnounceLevelWarn, "name": "警告"},
			{"v": app.AnnounceLevelImportant, "name": "重要"},
		},
	})
}

// adminAnnouncementSave 新建或更新一条公告
//
// body: {id?, title, content, level, enabled, require_ack, start_at, end_at}
// id 缺省 = 新建。
func (s *Server) adminAnnouncementSave(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	title := strings.TrimSpace(strOf(body, "title"))
	content := strings.TrimSpace(strOf(body, "content"))
	if title == "" {
		apiErr(w, "标题不能为空", 400)
		return
	}
	if content == "" {
		apiErr(w, "正文不能为空", 400)
		return
	}
	// 长度与列定义一致：title varchar(200)。
	// 超长直接拒绝而不是截断——截断会让管理员以为发出去的是完整内容。
	if len([]rune(title)) > 200 {
		apiErr(w, "标题最多 200 字", 400)
		return
	}
	if len([]rune(content)) > 20000 {
		apiErr(w, "正文最多 20000 字", 400)
		return
	}
	level := strOf(body, "level")
	if level != app.AnnounceLevelWarn && level != app.AnnounceLevelImportant {
		level = app.AnnounceLevelInfo
	}
	enabled := 1
	if intOfAny(body, "enabled") == 0 {
		enabled = 0
	}
	requireAck := 0
	if intOfAny(body, "require_ack") == 1 {
		requireAck = 1
	}
	// 时间字段：空串写 NULL（表示不限），非空按字面值存。
	// 前端用 <input type="datetime-local">，格式 YYYY-MM-DDTHH:MM，
	// 这里把 T 换成空格以匹配 MySQL 的 datetime 字面值。
	startAt := normDateTime(strOf(body, "start_at"))
	endAt := normDateTime(strOf(body, "end_at"))

	id := appInt(body, "id")
	if id > 0 {
		affected, _, err := s.App.DB.Exec(
			"UPDATE announcements SET title=?, content=?, level=?, enabled=?, "+
				"require_ack=?, start_at=?, end_at=? WHERE id=?",
			title, content, level, enabled, requireAck, startAt, endAt, id)
		if err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		if affected == 0 {
			apiErr(w, "公告不存在", 400)
			return
		}
		// 写库成功后才失效缓存（与内容库同序：反过来会留下「缓存空+库里旧值」）
		s.App.AnnouncementInvalidate()
		apiOK(w, map[string]any{"id": id})
		return
	}
	_, newID, err := s.App.DB.Exec(
		"INSERT INTO announcements (title, content, level, enabled, require_ack, start_at, end_at) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?)",
		title, content, level, enabled, requireAck, startAt, endAt)
	if err != nil {
		apiErr(w, "创建失败", 500)
		return
	}
	s.App.AnnouncementInvalidate()
	apiOK(w, map[string]any{"id": newID})
}

// adminAnnouncementDelete 删除一条公告
func (s *Server) adminAnnouncementDelete(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	id := appInt(body, "id")
	if id <= 0 {
		apiErr(w, "公告 id 无效", 400)
		return
	}
	affected, _, err := s.App.DB.Exec("DELETE FROM announcements WHERE id = ?", id)
	if err != nil {
		// 删除失败不失效缓存：库里还在，缓存里也还应该显示
		apiErr(w, "删除失败", 500)
		return
	}
	// 与 save 分支同口径：一行都没删说明公告已被删，回 404 而不是假装成功
	if affected == 0 {
		apiErr(w, "公告不存在", 404)
		return
	}
	s.App.AnnouncementInvalidate()
	apiOK(w, map[string]any{"id": id})
}

// normDateTime 把前端 datetime-local 的值转成 MySQL datetime 字面值
//
// 输入 "2026-12-10T20:00" 或 "2026-12-10T20:00:00"，输出 "2026-12-10 20:00:00"。
// 空串返回 nil（写 NULL = 不限）。
//
// 为什么接受两种：浏览器在秒为 0 时会省略秒位，不兼容会写进非法值，
// MySQL 严格模式下直接报错，管理员只会看到「保存失败」而不知为何。
func normDateTime(v string) any {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	v = strings.Replace(v, "T", " ", 1)
	if len(v) == 16 { // YYYY-MM-DD HH:MM
		v += ":00"
	}
	if len(v) != 19 {
		return nil // 格式不认识：按不限处理，不写脏值
	}
	return v
}
