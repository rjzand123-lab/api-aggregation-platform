// 安装向导模式的 HTTP 服务：进程「未安装」时唯一的入口。
// 详细决策记录已移入知识库与提交说明。
package httpsrv

import (
	"aiapigo/internal/app"
	"aiapigo/internal/install"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
// 详细决策记录已移入知识库与提交说明。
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
	_, _ = w.Write([]byte(assetVersioned(string(b))))
}

// ---- 合并自 installserver_part2.go ----

// 安装向导的写路径：run（建库 → 建表 → 管理员 → 配置 → 锁）与请求体参数解析。
//
// 本文件由 installserver.go 按职责拆分而来（合并在原 200 行硬上限之上）。

// installFail 安装失败响应：对外只给固定文案，原文进日志（2026-12-07 审查修复）
// 详细决策记录已移入知识库与提交说明。
func installFail(w http.ResponseWriter, stage, msg string, err error) {
	log.Printf("[install] %s失败: %v", stage, err)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": false, "error": msg, "stage": stage,
	})
}

// installRunMu 串行化 run：安装是「建库 + 建表 + 建管理员 + 写配置 + 写锁」的复合写，
// 详细决策记录已移入知识库与提交说明。
var installRunMu sync.Mutex

// run 执行安装
func (s *InstallServer) run(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "只支持 POST"})
		return
	}
	installRunMu.Lock()
	defer installRunMu.Unlock()

	// 安装锁是最后一道防线：已安装就拒绝，防止覆盖配置。
	// 必须在拿锁之后检测：并发请求里排在后面的那个，此刻锁文件已被写好了。
	if st := install.Detect(s.root); st.Installed {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok": false, "error": "已安装。如需重装，请先删除 install/.installed",
		})
		return
	}
	body, err := decodeJSONBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求体必须是合法 JSON"})
		return
	}
	p := installParamsFromBody(body)
	// Normalize 的报错是我们自己写的参数校验文案（"数据库名不能为空" 这类），
	// 不含驱动细节，可以原样回显——安装页需要它告诉用户改哪一项。
	if err := p.Normalize(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	// 1) 建库（临时连接：目标库可能还不存在）。已存在则不报错，返回 created=false。
	created, err := install.CreateDatabase(p)
	if err != nil {
		installFail(w, "建库", "数据库连接或建库失败：请检查数据库地址、账号、密码与 CREATE 权限后重试", err)
		return
	}

	// 2) 建表 + 管理员（幂等：只补缺失的表与缺失的管理员）
	res, err := install.RunWithParams(s.root, p, install.Options{
		Root:          s.root,
		AdminUser:     strOf(body, "admin_user"),
		AdminPassword: strOf(body, "admin_pass"),
	})
	if err != nil {
		installFail(w, "建表", "初始化数据库表结构失败：请检查数据库账号权限后重试", err)
		return
	}

	// 3) 生成正式配置
	cfgPath, err := install.WriteConfig(s.root, p,
		app.OrDefault(strOf(body, "timezone"), "Asia/Shanghai"), "1.2.0")
	if err != nil {
		installFail(w, "写配置", "写入配置文件失败：请确认站点目录对运行用户（www）可写后重试", err)
		return
	}

	// 4) 写安装锁（最后一步：前面失败都不写锁，可重试）
	if err := install.WriteLock(s.root, "1.2.0"); err != nil {
		installFail(w, "写安装锁", "写入安装锁失败：请确认站点目录对运行用户（www）可写后重试", err)
		return
	}
	// 管理员初始密码**不进响应体**（2026-12-09 审查 4.3）。
// 详细决策记录已移入知识库与提交说明。
	pwFile := ""
	if res.AdminCreated {
		path, werr := install.WriteInitialPasswordFile(s.root, res.AdminPassword)
		if werr != nil {
			log.Printf("[install] 管理员已创建，但初始密码写入文件失败：%v", werr)
		} else {
			// 响应里只给**相对站点根**的路径，不回绝对路径：
			// 该接口匿名可达，绝对路径会泄露服务器目录结构。
			log.Printf("[install] 管理员初始密码已写入 %s（0600）", path)
			pwFile = "install/.admin_initial_password"
		}
	}
	log.Printf("安装完成：库 %s，新建表 %d，管理员 %s", p.Name, len(res.TablesCreated), res.AdminUser)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		"data": map[string]any{
			"database_created": created,
			"tables_created":   len(res.TablesCreated),
			"tables_existed":   len(res.TablesExisted),
			"admin_created":    res.AdminCreated,
			"admin_user":       res.AdminUser,
			// 初始密码只落 0600 文件，这里只给路径；写失败时为空，前端按提示处理。
			"admin_password_file": pwFile,
			"config_path":         cfgPath,
			"login_url":           s.AdminLoginURL(),
		},
	})
}

// installParamsFromBody 从请求体提取数据库参数（缺省项用 DefaultDBParams 兜底）
func installParamsFromBody(body map[string]any) install.DBParams {
	d := install.DefaultDBParams()
	return install.DBParams{
		Host:        app.OrDefault(strOf(body, "host"), d.Host),
		Port:        intOr(body, "port", d.Port),
		Name:        strOf(body, "name"),
		User:        strOf(body, "user"),
		Pass:        strOf(body, "pass"),
		RedisHost:   app.OrDefault(strOf(body, "redis_host"), d.RedisHost),
		RedisPort:   intOr(body, "redis_port", d.RedisPort),
		RedisPrefix: app.OrDefault(strOf(body, "redis_prefix"), d.RedisPrefix),
	}
}

// intOr 取整数，缺失或非正时用默认值（JSON 数字落地是 float64，字符串来自手填表单）
func intOr(m map[string]any, k string, def int) int {
	v, ok := m[k]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case float64:
		if int(x) > 0 {
			return int(x)
		}
	case int:
		if x > 0 {
			return x
		}
	case int64:
		if int(x) > 0 {
			return int(x)
		}
	case string:
		if n := atoiSafe(x); n > 0 {
			return n
		}
	}
	return def
}

// atoiSafe 宽松解析整数（非数字返回 0）
func atoiSafe(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}
