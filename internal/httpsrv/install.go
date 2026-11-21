// 安装向导（Web）：/install 入口。
//
// 流程与历史 PHP 安装器一致：
//
//	检测安装锁 → 环境检查 → 填写数据库信息 → 建库 → 建表 → 生成配置 → 写锁
//
// 关键设计：
//   - **不依赖 config.Load**：首次安装时配置文件还不存在，本文件自带参数结构。
//   - 安装完成后必须写锁，否则任何人都能重复触发安装（会覆盖配置）。
//   - 库名/账号等全部走白名单与参数化，库名拼进 DDL 前已过 validIdent。
package httpsrv

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"aiapigo/internal/install"
)

// installRoutes 安装向导可用的动作
//
// 用 POST + action 字段而非 RESTful 路径：与项目其它接口风格一致（?route=）。
const installSessionKey = "install_ok"

// handleInstall 安装向导入口（页面 + 接口）
func (s *Server) handleInstall(w http.ResponseWriter, r *http.Request) {
	// 已安装且配置存在 → 直接跳首页，避免误入向导
	st := install.Detect(s.App.Cfg.Root)
	if st.Installed && st.ConfigExists {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}

	action := strings.TrimSpace(r.URL.Query().Get("action"))
	if action == "" && r.Method == http.MethodGet {
		s.serveInstallPage(w, r)
		return
	}

	switch action {
	case "status":
		// 环境检查用默认参数（此时还不知道用户要连哪个库）
		s.installStatus(w, r)
	case "check":
		s.installCheck(w, r)
	case "run":
		s.installRun(w, r)
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "未知动作: " + action})
	}
}

// serveInstallPage 输出安装向导页面。
//
// 页面放在 static/install.html，由这里读出来输出：这样页面可被前端工具直接编辑，
// 又不会被 static.go 的敏感路径规则挡住（/install 前缀被屏蔽，但本处理器先注册）。
func (s *Server) serveInstallPage(w http.ResponseWriter, r *http.Request) {
	p := filepath.Join(s.App.Cfg.Root, "static", "install.html")
	b, err := os.ReadFile(p)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"ok": false, "error": "安装页面缺失：" + p + "（" + err.Error() + "）",
		})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}

// installStatus 返回安装状态与默认参数，供页面初始化
func (s *Server) installStatus(w http.ResponseWriter, r *http.Request) {
	root := s.App.Cfg.Root
	st := install.Detect(root)
	d := install.DefaultDBParams()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		"data": map[string]any{
			"installed":        st.Installed,
			"config_exists":    st.ConfigExists,
			"migration_marked": st.MigrationMarked,
			"defaults": map[string]any{
				"host":         d.Host,
				"port":         d.Port,
				"redis_host":   d.RedisHost,
				"redis_port":   d.RedisPort,
				"redis_prefix": d.RedisPrefix,
			},
		},
	})
}

// installCheck 环境检查：目录可写、加密密钥、MySQL/Redis 连通性
func (s *Server) installCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "只支持 POST"})
		return
	}
	body, err := decodeJSONBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求体必须是合法 JSON"})
		return
	}
	p := dbParamsFromBody(body)
	// 环境检查阶段用户可能还没填库名/账号：此时只查本地环境（目录、密钥），
	// 数据库连通性留到「开始安装」时再连，避免把「没填」误报成「连不上」。
	skipDB := p.Name == "" || p.User == ""

	items := install.CheckEnv(s.App.Cfg.Root, p, skipDB)
	allOK := true
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		if it.Required && !it.OK {
			allOK = false
		}
		out = append(out, map[string]any{
			"name": it.Name, "ok": it.OK, "detail": it.Detail, "required": it.Required,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		"data": map[string]any{
			"can_install": allOK,
			"checks":      out,
		},
	})
}

// installRun 执行安装：建库 → 建表 → 管理员 → 配置 → 锁
func (s *Server) installRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "只支持 POST"})
		return
	}
	root := s.App.Cfg.Root

	// 安装锁是最后一道防线：已安装就拒绝，防止覆盖配置
	if st := install.Detect(root); st.Installed {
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
	p := dbParamsFromBody(body)
	if err := p.Normalize(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	// 1) 建库（用临时连接：此时目标库可能还不存在）
	created, err := install.CreateDatabase(p)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	// 2) 建表 + 初始化管理员（复用 install.Run 的建表能力）
	res, err := install.RunWithParams(root, p, install.Options{
		Root:          root,
		AdminUser:     strOf(body, "admin_user"),
		AdminPassword: strOf(body, "admin_pass"),
	})
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	// 3) 生成正式配置（含库名密码）
	cfgPath, err := install.WriteConfig(root, p,
		defaultStr(strOf(body, "timezone"), "Asia/Shanghai"), "1.2.0")
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	// 4) 写安装锁（最后一步：前面任一步失败都不写锁）
	if err := install.WriteLock(root, "1.2.0"); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}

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

// dbParamsFromBody 从请求体提取数据库参数
func dbParamsFromBody(body map[string]any) install.DBParams {
	d := install.DefaultDBParams()
	p := install.DBParams{
		Host:        defaultStr(strOf(body, "host"), d.Host),
		Port:        intOr(body, "port", d.Port),
		Name:        strOf(body, "name"),
		User:        strOf(body, "user"),
		Pass:        strOf(body, "pass"),
		RedisHost:   defaultStr(strOf(body, "redis_host"), d.RedisHost),
		RedisPort:   intOr(body, "redis_port", d.RedisPort),
		RedisPrefix: defaultStr(strOf(body, "redis_prefix"), d.RedisPrefix),
	}
	return p
}

