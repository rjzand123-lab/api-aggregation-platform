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
// ## 骨架层必须跟着文件走（2026-12-06 事故后改）
//
// 内容块按整页存 HTML，于是页面里的 script/link 标签也被一起存进库。
// 而导入是 INSERT IGNORE（只补缺不覆盖），文件里 bump 了 ?v= 或新增了
// script，库里那份**永远不会更新**。实测 38 条里 28 条与文件不一致，
// 其中 3 条缺 script——页面能打开但对应区块静默不工作。
//
// 因此这里不再无条件信任库里的正文：**以文件为骨架**，只把正文里的
// body 内容替换成库里的。库里有、文件里没有的 script 不会再被输出。
// 见 static_content_merge.go 的 mergeContentBody。
package httpsrv

import (
	"aiapigo/internal/app"
	"crypto/sha1"
	"encoding/hex"
	"log"
	"net/http"
	"os"
	"path/filepath"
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
//
// root 是站点根目录，用来读文件骨架（见文件头的「骨架层必须跟着文件走」）。
func (s *Server) servePageFromContent(w http.ResponseWriter, r *http.Request, path, root string) bool {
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
	// 库里的正文必须先与文件骨架合成，再输出。
	// 合成失败（文件读不到）就回退整个文件，而不是吐一个缺 script 的页面。
	body, ok := s.mergeWithFile(path, cb.Body, root)
	if !ok {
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
	etag := pageETag(cb.Version, body)
	h.Set("ETag", etag)
	if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	_, _ = w.Write([]byte(body))
	return true
}

// mergeWithFile 把库里的正文套进文件骨架
//
// 文件读不到（被删、路径异常）时返回 false，调用方回退到整个文件——
// 此时页面缺的是库里的新文案，但至少 script 齐全、功能可用。
// 反过来（输出库里那份没有骨架的正文）会让页面静默丢功能，更糟。
func (s *Server) mergeWithFile(path, dbBody, root string) (string, bool) {
	fileBody, err := os.ReadFile(filepath.Join(root, filepath.Clean("/"+path)))
	if err != nil {
		log.Printf("内容库合成失败 %s：读取文件骨架出错 %v（已回退文件）", path, err)
		return "", false
	}
	return mergeContentBody(string(fileBody), dbBody), true
}

// pageETag 由版本号与正文派生 ETag
//
// 混入正文哈希而不只用版本号：万一有人手工改库没动 version，
// 仅凭版本号会一直返回 304，用户永远看不到新内容。
func pageETag(version int, body string) string {
	sum := sha1.Sum([]byte(body))
	return "\"" + app.Itoa(version) + "-" + hex.EncodeToString(sum[:8]) + "\""
}
