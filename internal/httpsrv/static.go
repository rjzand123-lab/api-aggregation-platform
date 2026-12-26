// 静态资源托管：切换目录后由 Go 直接输出前端 html/js/css。
// 豁免：212 行（200 目标线之上，240 死线之下）。原因：整个文件只有 staticHandler 一个函数加它的敏感前缀黑名单表（blockedPrefixes），黑名单与遍历逻辑必须同处一处才能一眼核对「哪些目录不对外」。（2026-12-07 长缓存判定本身拆在 static_cache.go，这里只留一个 if + 提前 return。）
// 详细决策记录已移入知识库与提交说明。
package httpsrv

import (
	"log"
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
	// 2026-12-19 审查补：/testdata 含内容审核语料与真实用户样本，
	// /tools 含内部签名服务源码与 165MB 浏览器包，二者此前公网可直接下载。
	"/testdata", "/tools",
	// 2026-12-07 审查补：这三个目录此前都在黑名单外，实测公网可下
	// /bin/aiapigo（16MB 线上二进制）、/cmd/aiapigo/*.go（启动装配源码）、
	// /deploy/gemini-cli-secret.md（写明 client_secret 的落点与配置状态）。
	"/bin", "/cmd", "/deploy",
	// 自用模式的替代资源目录（2026-11-24 补）。
	//
	// 详细决策记录已移入知识库与提交说明。
	"/static/selfuse",
}

// blockedFiles 根目录下的工程文件：不是前端资源，一律不对外输出。
//
// 详细决策记录已移入知识库与提交说明。
var blockedFiles = []string{
	"/assets.go", "/aiapigo", "/aiapigo-linux-amd64", "/go.mod", "/go.sum", "/README.md", "/run.sh", "/DEPLOY.md",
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
		// 2026-12-19 审查补：点开头的路径一律不对外（.gitignore/.htaccess/.keys 等），
		// 只放行 .well-known（证书校验等标准用途）。
		if hasHiddenSegment(p) {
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
		// 详细决策记录已移入知识库与提交说明。
		selfUse := s.selfUseShrink(r)
		if selfUse {
			if app.SelfUseHidesPage(p) || s.selfUseHidesAdminPath(p) {
				http.NotFound(w, r)
				return
			}
			// 资源替代：前端 JS/HTML 本身也要换成不含敏感逻辑的版本。
			//
			// 为什么不能只靠「运行时隐藏」：JS/HTML 是浏览器必须下载才能
			// 运行的源码，条件分支不渲染时，文件里仍留着「余额」「注册」
			// 字样——F12 或直接访问该 URL 就能看到。必须换掉内容本身。
			if name, ok := app.SelfUseAssetOverride(p); ok {
				alt := filepath.Join(root, "static", "selfuse", name)
				if _, err := os.Stat(alt); err == nil {
					// 替代版不缓存：开关切换后要立刻拿到正确版本，
					// 否则浏览器可能用旧副本继续显示价格区。
					w.Header().Set("Cache-Control", "no-store")
					serveSelfUseFile(w, r, alt)
					return
				}
				// 替代文件缺失：退回原文件并记日志（宁可显示旧内容，
				// 也不要因为缺文件让整页脚本加载失败）
				log.Printf("自用模式：替代资源缺失 %s（期望 static/selfuse/%s），已回退原文件", p, name)
			}
		}
		// 绝不把 .php 当静态文件输出。
		//
		// 详细决策记录已移入知识库与提交说明。
		if strings.EqualFold(filepath.Ext(p), ".php") {
			http.NotFound(w, r)
			return
		}
		// 安全响应头（与 PHP bootstrap 输出一致）
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		// 与 securityHeaders 同一条策略（见 server_part3.go 的说明）：
		// 页面里的 <meta> frame-ancestors 会被浏览器忽略，改为响应头下发。
		h.Set("Content-Security-Policy", "frame-ancestors 'self'")

		// 缓存策略（2026-11-24 补）。
		//
		// 详细决策记录已移入知识库与提交说明。
		if assetImmutable(w, r) {
			fs.ServeHTTP(w, r)
			return
		}
		h.Set("Cache-Control", "no-cache")

		// 目录请求：只认 index.html，**绝不列目录**
		//
		// 详细决策记录已移入知识库与提交说明。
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
				// 内容库优先：数据库里这一页有内容就输出它，否则回退文件。
				// 自用模式的替代资源在上面已经先行返回，不会被这里覆盖。
				if !selfUse && s.servePageFromContent(w, r, p+"index.html", root) {
					return
				}
				// 自用模式：目录首页同样要换替代版本（2026-11-23）
				//
				// 访问 / 时 r.URL.Path 是 "/" 而非 "/index.html"，走的正是
				// 这个目录分支——若只在上面的精确路径匹配里做替代，首页
				// 会绕过替代直接输出原文件（实测：/ 仍返回含价格区的原版）。
				if selfUse {
					if name, ok := app.SelfUseAssetOverride(p + "index.html"); ok {
						alt := filepath.Join(root, "static", "selfuse", name)
						if _, err := os.Stat(alt); err == nil {
							w.Header().Set("Cache-Control", "no-store")
							serveSelfUseFile(w, r, alt)
							return
						}
						log.Printf("自用模式：替代资源缺失 %s（期望 static/selfuse/%s），已回退原文件", p+"index.html", name)
					}
				}
				serveHTMLFile(w, r, idx)
				return
			}
			http.NotFound(w, r)
			return
		}
		// 内容库优先（普通 .html 文件）：数据库有内容就用数据库的，
		// 没有则落到 fs.ServeHTTP 输出文件。文件永远是兜底。
		if isHTMLLike(p) && !selfUse && s.servePageFromContent(w, r, p, root) {
			return
		}
		// HTML 文件兜底输出：注入当前资源版本号（占位符/旧哈希统一替换成全局版本）
		if isHTMLLike(p) {
			full := filepath.Join(root, filepath.Clean("/"+p))
			serveHTMLFile(w, r, full)
			return
		}
		fs.ServeHTTP(w, r)
	})
}

// hasHiddenSegment 路径是否含点开头的段（.well-known 例外）
func hasHiddenSegment(p string) bool {
	for _, seg := range strings.Split(strings.Trim(p, "/"), "/") {
		if strings.HasPrefix(seg, ".") && seg != ".well-known" {
			return true
		}
	}
	return false
}
