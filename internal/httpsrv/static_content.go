// HTML 页面从数据库输出（2026-12-06）。
//
// ## 职责边界
//
// static.go 负责「这个请求该不该放行」（路径遍历、敏感目录、自用模式、
// 缓存策略）；本文件只负责「放行之后，HTML 正文从哪来」。
// 拆开是因为两者改动的理由完全不同：前者动一次要重新审安全边界，
// 后者只是内容来源的变化，混在一起会让安全审查看不到重点。
//
// ## 取值顺序
//
// 数据库 → 文件。**文件永远是兜底**，这条不能反过来：
//   - 数据库没导入、被误删、Redis 与 DB 都挂 → 页面仍能打开
//   - 管理员把某页「下架」= 回退到文件版本，而不是变成白屏
//
// ## 为什么按整页存，而不是拆成片段
//
// 拆片段（标题一个键、正文一个键）看着更「结构化」，但本项目页面之间
// 共享的只有导航与页脚，而这两块已经由 site-header.js / sidebar 在运行时
// 渲染。正文部分各页完全不同，拆成片段只会让「改一段话」变成「改五个键」，
// 管理员在后台反而更难操作。整页存 = 后台看到的就是用户看到的那一页。
package httpsrv

import (
	"crypto/sha1"
	"encoding/hex"
	"log"
	"net/http"
	"strings"
)

// contentPageKey 页面路径 → 内容键
//
// 形如 "/user/terms.html" → "page:user/terms.html"。
// 去掉前导斜杠是为了让键名符合 contentKeyValid 的白名单
// （键名会拼进 Redis key，不能让开头就是斜杠）。
func contentPageKey(p string) string {
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		p = "index.html"
	}
	return "page:" + p
}

// isHTMLLike 是否是需要走内容库的页面
//
// 只处理 .html：CSS/JS/图片是骨架层，进库既没法 review 也没法回滚，
// 而且它们会被浏览器长时间缓存，放库里反而增加每次回源的负担。
func isHTMLLike(p string) bool {
	return strings.HasSuffix(strings.ToLower(p), ".html")
}

// servePageFromContent 尝试用数据库内容输出页面；返回 true 表示已处理
//
// 任何一步失败都返回 false，让调用方回退到文件——
// 「内容库坏了」不应该表现为「网站打不开」。
func (s *Server) servePageFromContent(w http.ResponseWriter, r *http.Request, path string) bool {
	if s.App == nil || s.App.DB == nil {
		return false
	}
	cb, err := s.App.ContentGet(contentPageKey(path))
	if err != nil {
		log.Printf("内容库读取失败 %s：%v（已回退文件）", path, err)
		return false
	}
	if cb == nil || cb.Body == "" {
		return false
	}

	h := w.Header()
	// 内容随管理员保存即时变化，必须每次回源校验。
	// 这里不能用长缓存：页面不是带 hash 的静态资源，URL 不变而内容会变。
	h.Set("Cache-Control", "no-cache")
	h.Set("Content-Type", "text/html; charset=utf-8")
	// ETag 由 version + 正文哈希派生：未修改时浏览器发 If-None-Match
	// 直接拿 304，省掉正文传输。
	// 只算一次：pageETag 内部要做 sha1，正文可达十几 KB，没必要算两遍。
	etag := pageETag(cb.Version, cb.Body)
	h.Set("ETag", etag)
	if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	_, _ = w.Write([]byte(cb.Body))
	return true
}

// pageETag 由版本号与正文派生 ETag
//
// 混入正文哈希而不只用版本号：万一有人手工改库没动 version，
// 仅凭版本号会一直返回 304，用户永远看不到新内容。
func pageETag(version int, body string) string {
	sum := sha1.Sum([]byte(body))
	return "\"" + itoa(version) + "-" + hex.EncodeToString(sum[:8]) + "\""
}
