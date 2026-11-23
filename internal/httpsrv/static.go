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

	"aiapigo/internal/app"
)

// blockedPrefixes 敏感路径前缀（切换后由 Go 承担与 nginx 同等的收口责任）
var blockedPrefixes = []string{
	"/.keys", "/.git", "/common", "/wiki", "/install", "/proxy",
	"/internal", "/runtime", "/scripts", "/docs",
}

// blockedFiles 根目录下的工程文件：不是前端资源，一律不对外输出。
//
// 为什么需要它：blockedPrefixes 只按「目录前缀」拦，根目录的**单个文件**全被
// 放行。实测 /go.mod、/README.md、/run.sh 都能被公网直接读到——其中 run.sh
// 含服务器绝对路径、监听端口与部署结构，README.md 含安装步骤与端口约定，
// 属于典型的信息泄露（security-audit.sh 的「敏感文件」一项就是这样报出来的）。
//
// 用白名单思路更稳，但根目录既有 index.html、404.html，也有前端要引用的样式；
// 逐个补黑名单可在不放宽任何现有页面的前提下收口，且新增此类文件时容易维护。
var blockedFiles = []string{
	"/go.mod", "/go.sum", "/README.md", "/run.sh", "/DEPLOY.md",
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
		// 根目录工程文件收口（go.mod/README/run.sh 等，见 blockedFiles 注释）
		for _, f := range blockedFiles {
			if p == f {
				http.NotFound(w, r)
				return
			}
		}
		// 自用模式：被下线的页面视为「不存在」（2026-11-23）
		//
		// 用 404 而不是 403/重定向：
		//   403 等于承认「这里有东西但你无权」，探测者会据此推断站点原有
		//   注册/余额/卡密体系；重定向会留下 Location 痕迹。404 与访问一个
		//   从未存在过的路径完全一致，无法区分。
		//
		// 判定放在静态层而非前端 JS：直接输入 URL 也要挡住，不能只靠菜单隐藏。
		if s.App != nil && s.App.SelfUseModeOn() {
			if app.SelfUseHidesPage(p) || app.SelfUseHidesAdminPage(p) {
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
