// 安装向导模式的 HTTP 服务。
//
// 与正常模式的区别：**不初始化 App**（没有 config.php、可能也没有库）。
// 只挂载安装向导相关的 3 个接口 + 安装页面 + 少量静态资源，
// 其余路径一律返回「请先完成安装」，避免暴露半成品服务。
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

// handle 安装向导页面与接口
func (s *InstallServer) handle(w http.ResponseWriter, r *http.Request) {
	// 已安装（可能是另一个进程刚装完）→ 跳首页，提示重启
	if st := install.Detect(s.root); st.Installed && st.ConfigExists {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8">
<div style="font:15px/1.7 -apple-system,'PingFang SC',sans-serif;max-width:560px;margin:80px auto;padding:0 24px;color:#0f172a">
<h2 style="margin:0 0 12px">安装已完成</h2>
<p style="color:#5b6b82">服务需要重启才能以正式模式运行。请回到终端重启进程，然后访问首页。</p>
<p><a href="/" style="color:#2563eb">前往首页</a></p></div>`))
		return
	}

	action := strings.TrimSpace(r.URL.Query().Get("action"))
	if action == "" && r.Method == http.MethodGet {
		s.servePage(w, r)
		return
	}
	switch action {
	case "check":
		s.check(w, r)
	case "run":
		s.run(w, r)
	case "status":
		st := install.Detect(s.root)
		d := install.DefaultDBParams()
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true,
			"data": map[string]any{
				"installed":     st.Installed,
				"config_exists": st.ConfigExists,
				"defaults": map[string]any{
					"host": d.Host, "port": d.Port,
					"redis_host": d.RedisHost, "redis_port": d.RedisPort,
					"redis_prefix": d.RedisPrefix,
				},
			},
		})
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "未知动作: " + action})
	}
}

// servePage 输出安装页面
func (s *InstallServer) servePage(w http.ResponseWriter, r *http.Request) {
	p := filepath.Join(s.root, "static", "install.html")
	b, err := os.ReadFile(p)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"ok": false, "error": "安装页面缺失：" + p,
		})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

// check 环境检查
func (s *InstallServer) check(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "只支持 POST"})
		return
	}
	body, err := decodeJSONBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求体必须是合法 JSON"})
		return
	}
	p := installParamsFromBody(body)
	if err := p.Normalize(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	items := install.CheckEnv(s.root, p, false)
	canInstall := true
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		if it.Required && !it.OK {
			canInstall = false
		}
		out = append(out, map[string]any{
			"name": it.Name, "ok": it.OK, "detail": it.Detail, "required": it.Required,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"data": map[string]any{"can_install": canInstall, "checks": out},
	})
}

// run 执行安装
func (s *InstallServer) run(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "只支持 POST"})
		return
	}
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
	if err := p.Normalize(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	// 1) 建库（临时连接：目标库可能还不存在）
	created, err := install.CreateDatabase(p)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	// 2) 建表 + 管理员
	res, err := install.RunWithParams(s.root, p, install.Options{
		Root:          s.root,
		AdminUser:     strOf(body, "admin_user"),
		AdminPassword: strOf(body, "admin_pass"),
	})
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	// 3) 生成正式配置
	cfgPath, err := install.WriteConfig(s.root, p,
		defaultStr(strOf(body, "timezone"), "Asia/Shanghai"), "1.2.0")
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	// 4) 写安装锁（最后一步：前面失败都不写锁，可重试）
	if err := install.WriteLock(s.root, "1.2.0"); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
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
			"admin_password":   res.AdminPassword,
			"config_path":      cfgPath,
			"login_url":        "/yqapi/login.html",
		},
	})
}

// installParamsFromBody 从请求体提取数据库参数
func installParamsFromBody(body map[string]any) install.DBParams {
	d := install.DefaultDBParams()
	return install.DBParams{
		Host:        defaultStr(strOf(body, "host"), d.Host),
		Port:        intOr(body, "port", d.Port),
		Name:        strOf(body, "name"),
		User:        strOf(body, "user"),
		Pass:        strOf(body, "pass"),
		RedisHost:   defaultStr(strOf(body, "redis_host"), d.RedisHost),
		RedisPort:   intOr(body, "redis_port", d.RedisPort),
		RedisPrefix: defaultStr(strOf(body, "redis_prefix"), d.RedisPrefix),
	}
}

// intOr 取整数，缺失或非正时用默认值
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
