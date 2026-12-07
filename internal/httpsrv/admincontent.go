// 后台：页面内容管理（2026-12-06）。
//
// 四条路由：
//
//	content_list     ro: true   列出全部内容块（含已下架）
//	content_get      ro: true   取单条完整正文（列表不带正文，避免一次拉几 MB）
//	content_save     写         新建或更新
//	content_toggle   写         上架/下架
//
// ## 为什么列表不带正文
//
// 39 个页面正文合计约 160KB，全量带回列表会让后台每次打开内容页都传一遍，
// 而管理员一次只看一条。列表只给键、标题、版本、更新时间，
// 点开某条再走 content_get 拉正文。
//
// ## 权限
//
// 全部路由都在 adminHandlers 表里，走统一的「管理员登录态」校验
// （adminapi.go 的分发表在调用前已校验 sess）。这里不再重复判断，
// 但也不允许把这些路由挂到用户端。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminContentHandler 路由分发
func adminContentHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "content_list":
		s.adminContentList(w, r)
	case "content_get":
		s.adminContentGet(w, r)
	case "content_save":
		s.adminContentSave(w, r, sess)
	case "content_toggle":
		s.adminContentToggle(w, r)
	}
}

// adminContentList 列出全部内容块（不含正文）
func (s *Server) adminContentList(w http.ResponseWriter, r *http.Request) {
	list, err := s.App.ContentList()
	if err != nil {
		apiErr(w, "读取失败", 500)
		return
	}
	// 正文剥掉：列表页不需要，传输量差两个数量级
	out := make([]map[string]any, 0, len(list))
	for _, cb := range list {
		out = append(out, map[string]any{
			"key":        cb.Key,
			"title":      cb.Title,
			"format":     cb.Format,
			"enabled":    cb.Enabled,
			"version":    cb.Version,
			"updated_at": cb.Updated,
			"bytes":      len(cb.Body),
		})
	}
	apiOK(w, map[string]any{"list": out})
}

// adminContentGet 取单条完整正文
func (s *Server) adminContentGet(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if key == "" {
		apiErr(w, "缺少内容键", 400)
		return
	}
	// 后台要能打开已下架的继续编辑，因此用 ContentGetAny 而不是 ContentGet
	cb, err := s.App.ContentGetAny(key)
	if err != nil {
		apiErr(w, "读取失败", 500)
		return
	}
	if cb == nil {
		apiErr(w, "内容不存在", 404)
		return
	}
	apiOK(w, map[string]any{
		"key": cb.Key, "title": cb.Title, "body": cb.Body,
		"format": cb.Format, "enabled": cb.Enabled,
		"version": cb.Version, "updated_at": cb.Updated,
	})
}

// adminContentSave 新建或更新内容
func (s *Server) adminContentSave(w http.ResponseWriter, r *http.Request, sess *session) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "参数错误", 400)
		return
	}
	key := strOf(body, "key")
	title := strOf(body, "title")
	text := strOf(body, "body")
	format := strOf(body, "format")
	if format == "" {
		format = app.ContentFormatHTML
	}
	// 管理员身份进 updated_by，便于事后追溯「谁改的」
	by := ""
	if sess != nil {
		by = sess.Name
	}
	cb, err := s.App.ContentSave(key, title, text, format, by)
	if err != nil {
		// 校验失败与写库失败在 ContentSave 里都是 error，无法在 HTTP 层区分；
		// 一律收敛成一句可操作的话 + 日志原文（原来会把 DB 驱动错误回给前端）。
		serverErr(w, r, "admin_content_save", "保存失败，请检查内容键、格式与正文后重试", err)
		return
	}
	apiOK(w, map[string]any{"key": cb.Key, "version": cb.Version})
}

// adminContentToggle 上架/下架
//
// 下架 = 回退到文件版本，不是删除。管理员改坏了可以下架止损，
// 而不是只能硬着头皮修——文件始终是那一份能打开的兜底。
func (s *Server) adminContentToggle(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "参数错误", 400)
		return
	}
	key := strOf(body, "key")
	enabled := intOfAny(body, "enabled") == 1
	if err := s.App.ContentSetEnabled(key, enabled); err != nil {
		serverErr(w, r, "admin_content_toggle", "操作失败，请稍后重试", err)
		return
	}
	apiOK(w, map[string]any{"key": key, "enabled": enabled})
}
