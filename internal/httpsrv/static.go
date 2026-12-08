// 静态资源托管：切换目录后由 Go 直接输出前端 html/js/css。
// 豁免：212 行（200 目标线之上，240 死线之下）。原因：整个文件只有 staticHandler 一个函数加它的敏感前缀黑名单表（blockedPrefixes），黑名单与遍历逻辑必须同处一处才能一眼核对「哪些目录不对外」。（2026-12-07 长缓存判定本身拆在 static_cache.go，这里只留一个 if + 提前 return。）
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// 安全约束（与 nginx 现存规则对齐，不能因为换实现而放开）：
//   - 拒绝 ../ 路径遍历
//   - 敏感目录（.keys / common / wiki / install / proxy / 源码目录）一律 404
//   - 只允许已存在的普通文件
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
	// 2026-12-07 审查补：这三个目录此前都在黑名单外，实测公网可下
	// /bin/aiapigo（16MB 线上二进制）、/cmd/aiapigo/*.go（启动装配源码）、
	// /deploy/gemini-cli-secret.md（写明 client_secret 的落点与配置状态）。
	"/bin", "/cmd", "/deploy",
	// 自用模式的替代资源目录（2026-11-24 补）。
	//
	// 这些文件只用于「自用模式下替换原文件」，本身绝不该被直接请求——
	// 它由 staticHandler 内部按 SelfUseAssetOverride 读取并输出。
	//
	// 不拦截的后果：任何人访问 /static/selfuse/ 都能看到一组「精简版」
	// 前端文件（没有余额/注册/卡密/费率菜单），据此可直接推断本站存在
	// 「自用模式」切换机制，进而猜测完整形态下有哪些运营功能。
	// 这正是自用模式要隐藏的信息，属于典型的信息泄露。
	"/static/selfuse",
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
					h := w.Header()
					h.Set("Cache-Control", "no-store")
					http.ServeFile(w, r, alt)
					return
				}
				// 替代文件缺失：退回原文件并记日志（宁可显示旧内容，
				// 也不要因为缺文件让整页脚本加载失败）
				log.Printf("自用模式：替代资源缺失 %s（期望 static/selfuse/%s），已回退原文件", p, name)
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
		// 与 securityHeaders 同一条策略（见 server_part3.go 的说明）：
		// 页面里的 <meta> frame-ancestors 会被浏览器忽略，改为响应头下发。
		h.Set("Content-Security-Policy", "frame-ancestors 'self'")

		// 缓存策略（2026-11-24 补）。
		//
		// 为什么必须有：原先这里完全不发 Cache-Control，浏览器会启用
		// **启发式缓存**（RFC 7234：无显式指令时按 Last-Modified 推算，
		// 常缓存数天）。后果是「改了前端文件、用户看不到更新」——
		// 实测踩过三次：首页样式不生效、管理员额外额度按钮不出现、
		// 各类「改了没反应」，排查时都像功能坏了，实际是被旧缓存挡住。
		//
		// 取值理由：
		//   no-cache 不是「不缓存」，而是「可以存，但每次必须回源校验」。
		//   配合 http.ServeFile 自动输出的 Last-Modified/ETag，
		//   未修改时返回 304（几乎零开销），修改后立刻拿到新内容。
		//   比 max-age=0 更强：后者部分浏览器仍可能复用过期副本。
		//
		// 例外：带 ?v=<内容哈希> 且哈希与当前文件一致的 js/css 发长缓存（2026-12-07）。
		//
		// 旧注释说「引用处普遍没有版本号参数，做不到内容变→URL 变」，这个前提
		// 已经不成立：scripts/bump-asset-version.sh 已给全部 js/css 引用补上内容
		// 哈希。仍然保留 no-cache 的代价是每次打开后台都要回源校验 25~53 个资源，
		// 手机网络上光等待就接近 1 秒（详见 static_cache.go 文件头）。
		//
		// 判定放在这里、用提前 return 而不是改造 http.FileServer：缓存策略只该
		// 在「决定怎么发响应头」这一处做，不扩散到文件服务的实现里。
		if assetImmutable(w, r, root) {
			fs.ServeHTTP(w, r)
			return
		}
		h.Set("Cache-Control", "no-cache")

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
							http.ServeFile(w, r, alt)
							return
						}
						log.Printf("自用模式：替代资源缺失 %s（期望 static/selfuse/%s），已回退原文件", p+"index.html", name)
					}
				}
				http.ServeFile(w, r, idx)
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
		fs.ServeHTTP(w, r)
	})
}
