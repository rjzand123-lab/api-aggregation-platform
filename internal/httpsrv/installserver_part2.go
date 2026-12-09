// 安装向导的写路径：run（建库 → 建表 → 管理员 → 配置 → 锁）与请求体参数解析。
//
// 本文件由 installserver.go 按职责拆分而来（合并在原 200 行硬上限之上）。
package httpsrv

import (
	"log"
	"net/http"
	"sync"

	"aiapigo/internal/app"
	"aiapigo/internal/install"
)

// installFail 安装失败响应：对外只给固定文案，原文进日志（2026-12-07 审查修复）
//
// 改前直接把 err.Error() 回给浏览器：未安装态人人可访问安装页，于是
// "Access denied for user 'x'@'y'"、建库 SQL、文件绝对路径这些驱动/路径细节
// 全部外泄，同时可以拿安装页当内网探活口（换 host:port 看回什么错）。
// 现在对外只有一句可操作的话，排障靠日志（install 段，含 stage 与原始错误）。
func installFail(w http.ResponseWriter, stage, msg string, err error) {
	log.Printf("[install] %s失败: %v", stage, err)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": false, "error": msg, "stage": stage,
	})
}

// installRunMu 串行化 run：安装是「建库 + 建表 + 建管理员 + 写配置 + 写锁」的复合写，
// 并发两次 run 会各自读完 install.Detect（都判「未安装」）再一起往下走——
// 第二个请求因此可能重复初始化管理员、重复覆盖配置。加上这把锁后，
// 第二个请求拿到锁时锁文件已经写好，会走到 403「已安装」分支，行为是 fail-closed。
//
// 为什么进程级锁就够：安装模式的进程独占端口，同一站点根不可能有两个进程
// 同时在跑 run（多进程要各自绑不同地址，那是部署错误而不是正常路径）。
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
	//
	// 改前这里直接把明文 admin_password 回给浏览器：/install 在未安装态匿名可达，
	// 同一台机器上先到者即拿到管理员。现在与 CLI 路径（cmd/aiapigo/main_part2.go
	// 的 logInstallResult）完全一致——写站点内 0600 一次性文件，响应里只给文件路径，
	// 日志里也不打印密码，只打印账号与路径。
	//
	// 写文件失败也不回退到「返回明文」：宁可让运维用 CLI 重置，也不把密码
	// 塞进一个匿名可读的 HTTP 响应里。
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
