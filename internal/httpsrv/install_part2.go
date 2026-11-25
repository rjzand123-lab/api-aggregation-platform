// 本文件由 install.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/install"
	"net/http"
)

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
			"login_url":        s.AdminLoginURL(),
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
