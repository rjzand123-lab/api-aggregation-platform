// 安装向导模式的 HTTP 服务：进程「未安装」时唯一的入口。
//
// 与正常模式的区别：**不初始化 App**（没有配置文件、可能也没有库）。
// 只挂载安装向导的 3 个接口 + 安装页面 + 少量静态资源，
// 其余路径一律返回「请先完成安装」，避免暴露半成品服务。
//
// 为什么安装向导只有这一份实现：cmd/aiapigo/main.go 按 install.Detect 的结论
// 二选一启动——未安装只启动本服务，已安装只启动正式模式的 Server，两者互斥。
// 所以正式模式的 /install 永远无事可做，只 302 回首页（见 (*Server).handleInstall）。
// 历史上这里曾有两份逐字重复的向导实现（*Server 版在 install.go + install_part2.go），
// 已因三处行为分叉（已安装分支、status 字段、完成日志）合并到本实现并删除。
package httpsrv

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"aiapigo/internal/install"
)

// InstallServer 未安装时使用的极简服务
type InstallServer struct {
	root string
}

// NewInstallServer 构造安装向导服务
func NewInstallServer(root string) *InstallServer { return &InstallServer{root: root} }

// Handler 安装向导模式的路由
func (s *InstallServer) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/install", s.handle)
	mux.HandleFunc("/install/", s.handle)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "mode": "install", "installed": false,
		})
	})
	// 安装页需要的少量静态资源（CSS 内联在页面里，这里只兜底 favicon）
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// 首页请求直接引导到安装向导
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			http.Redirect(w, r, "/install", http.StatusFound)
			return
		}
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok":    false,
			"error": "服务尚未安装，请先访问 /install 完成安装",
		})
	})
	return securityHeaders(mux)
}

// handleInstall 正式模式下的 /install 入口：一律 302 回首页。
//
// 正式模式的 Server 只会在「已安装」状态下启动（安装锁或配置文件任一存在，
// 详见 cmd/aiapigo/main.go 的 install.Detect 分支），此时向导没有任何可做的事：
// 真要重装必须重启成安装模式（进程的 App 单例与配置都只初始化一次）。
// 向导的实现只在 InstallServer 里，这里刻意不留第二份。
func (s *Server) handleInstall(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/", http.StatusFound)
}

// handle 安装向导页面与接口
func (s *InstallServer) handle(w http.ResponseWriter, r *http.Request) {
	// 已安装（可能是另一个进程刚装完）→ 提示重启，不再提供任何安装动作
	if st := install.Detect(s.root); st.Installed && st.ConfigExists {
		serveInstalledPage(w)
		return
	}

	action := strings.TrimSpace(r.URL.Query().Get("action"))
	if action == "" && r.Method == http.MethodGet {
		s.servePage(w, r)
		return
	}
	switch action {
	case "status":
		s.status(w, r)
	case "check":
		s.check(w, r)
	case "run":
		s.run(w, r)
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "未知动作: " + action})
	}
}

// serveInstalledPage 「装好了但进程还在向导模式」的提示页。
//
// 这里不能用 302 回首页：向导模式的进程没有 App，首页会落到 Handler 的兜底
// 「服务尚未安装」，用户会看到自相矛盾的两句话。此时用户唯一该做的是重启进程，
// 页面就只讲这一件事。
func serveInstalledPage(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8">
<div style="font:15px/1.7 -apple-system,'PingFang SC',sans-serif;max-width:560px;margin:80px auto;padding:0 24px;color:#0f172a">
<h2 style="margin:0 0 12px">安装已完成</h2>
<p style="color:#5b6b82">服务需要重启才能以正式模式运行。请回到终端重启进程，然后访问首页。</p>
<p><a href="/" style="color:#2563eb">前往首页</a></p></div>`))
}

// servePage 输出安装页面。
//
// 页面放在 static/install.html，由这里读出来输出：这样页面可被前端工具直接编辑，
// 又不会被 static.go 的敏感路径规则挡住（/install 前缀被屏蔽，但本处理器先注册）。
// 读取失败只回固定文案 + 日志，不回显绝对路径与 OS 错误（见下方注释）。
func (s *InstallServer) servePage(w http.ResponseWriter, r *http.Request) {
	p := filepath.Join(s.root, "static", "install.html")
	b, err := os.ReadFile(p)
	if err != nil {
		// 对外只给固定文案（2026-12-07 审查修复）：路径与 OS 错误原文
		// （权限不足 = 目录属主/权限不对）属于服务端内部信息，安装页匿名可访问，
		// 不该回给浏览器。原文进日志：缺文件、权限不足、路径拼错三种情况
		// 在日志里一眼可分（安装期最常见的失败就是目录属主不是 www）。
		log.Printf("[install] 读取安装页面失败 %s: %v", p, err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"ok": false, "error": "安装页面不可用，请检查站点 static/install.html 是否存在且可读（详见服务端日志）",
		})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}
