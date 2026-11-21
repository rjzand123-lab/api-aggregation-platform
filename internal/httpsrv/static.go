// 静态资源托管：切换目录后由 Go 直接输出前端 html/js/css。
//
// 安全约束（与 nginx 现存规则对齐，不能因为换实现而放开）：
//   - 拒绝 ../ 路径遍历
//   - 敏感目录（.keys / common / wiki / install / proxy / 源码目录）一律 404
//   - 只允许已存在的普通文件
package httpsrv

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// blockedPrefixes 敏感路径前缀（切换后由 Go 承担与 nginx 同等的收口责任）
var blockedPrefixes = []string{
	"/.keys", "/.git", "/common", "/wiki", "/install", "/proxy",
	"/internal", "/runtime", "/scripts", "/docs",
}

// staticHandler 托管静态文件
func (s *Server) staticHandler() http.Handler {
	root := s.Static
	if root == "" {
		root = s.App.Cfg.Root
	}
	fs := http.FileServer(http.Dir(root))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		// 路径遍历防护
		if strings.Contains(p, "..") {
			http.NotFound(w, r)
			return
		}
		for _, b := range blockedPrefixes {
			if p == b || strings.HasPrefix(p, b+"/") {
				http.NotFound(w, r)
				return
			}
		}
		// 绝不把 .php 当静态文件输出。
		//
		// Go 不执行 PHP，若放行就会把源码原文吐给浏览器（实测 /yqapi/index.php
		// 返回 200 + 完整 PHP 源码，含 require 路径与逻辑分支）——这是源码泄露。
		// 真正的 PHP 入口（/api/admin.php、/api/user.php）已在 mux 上注册了独立
		// 处理器，根本走不到这里，因此这里一律 404 不会影响任何接口。
		if strings.EqualFold(filepath.Ext(p), ".php") {
			http.NotFound(w, r)
			return
		}
		// 安全响应头（与 PHP bootstrap 输出一致）
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")

		// 目录请求：只认 index.html，**绝不列目录**
		//
		// 原实现目录下没有 index.html 就交给 fs.ServeHTTP，http.FileServer 会
		// 直接输出目录清单。后台目录（如 yqapi/）历史上只有 index.php（由 PHP
		// 做登录跳转），Go 不执行 PHP，于是未登录访问 /yqapi/ 会把整站后台的
		// 页面文件名全部列出来 —— 既泄露结构，又让人误以为「进了后台还没登录」。
		full := filepath.Join(root, filepath.Clean("/"+p))
		if fi, err := os.Stat(full); err == nil && fi.IsDir() {
			// 目录必须带尾斜杠：访问 /yqapi（无斜杠）时若直接吐 index.html，
			// 浏览器会把基础路径当成站点根，页面内相对路径 login.html 就解析成
			// /login.html —— 根目录没有该文件，用户看到 404（实测踩过）。
			// 重定向到 /yqapi/ 后相对路径才落在正确目录，这也是 nginx/Apache 的标准行为。
			if !strings.HasSuffix(p, "/") {
				http.Redirect(w, r, p+"/", http.StatusMovedPermanently)
				return
			}
			idx := filepath.Join(full, "index.html")
			if _, err := os.Stat(idx); err == nil {
				http.ServeFile(w, r, idx)
				return
			}
			http.NotFound(w, r)
			return
		}
		fs.ServeHTTP(w, r)
	})
}
