// 本文件由 installserver.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/install"
	"log"
	"net/http"
)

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
			"login_url":        s.AdminLoginURL(),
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
