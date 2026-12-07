// 管理端用户路由：用户列表 / 建号 / 改档 / 批量封禁删除 / 重置密码 / 查看自有源。
//
// 从 admincore.go 拆出（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

func (s *Server) adminUsers(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "users":
		s.adminUsersUsers(w, r)
	case "user_create":
		s.adminUsersUserCreate(w, r)
	case "user_set_level":
		s.adminUsersUserSetLevel(w, r)
	case "user_set_relay_enabled":
		s.adminUsersUserSetRelayEnabled(w, r)
	case "user_batch":
		s.adminUsersUserBatch(w, r)
	case "user_toggle":
		s.adminUsersUserToggle(w, r)
	case "user_reset_pass":
		s.adminUsersUserResetPass(w, r)
	// 2026-12-07 审查修复：路由表把 user_set_rpm_unlimited 指向本 dispatcher，
	// 但这里一直缺这个 case——请求 200 空 body，前端以为保存成功，开关实际没生效。
	case "user_set_rpm_unlimited":
		s.adminUsersUserSetRPMUnlimited(w, r)
	case "user_sources":
		s.adminUsersUserSources(w, r)
	}
}

// adminUsersUsers users 路由分支（从 adminUsers 拆出）
func (s *Server) adminUsersUsers(w http.ResponseWriter, r *http.Request) {
	rows, err := s.App.DB.Query(
		`SELECT id, username, level, enabled, balance, granted_balance, granted_expire_at,
		        relay_enabled, relay_protocols, is_contributor, rpm_unlimited, created_at
		 FROM users ORDER BY id DESC`)
	if err != nil {
		apiErr(w, "查询失败", 500)
		return
	}
	// 密钥数 / 自有源数一次聚合查出（原来是逐用户 QueryRow，N+1 查询；
	// 用户一多列表就明显变慢）。
	keyCounts := s.countByUser("client_keys")
	srcCounts := s.countByUser("api_sources")
	// 额外额度状态一次批量查出（不逐用户查，同样避免 N+1）。
	// 列表只展示「有无 + 剩余」这种一眼可读的信息，详情进设置弹窗。
	grantMap := s.grantStatusByUser()

	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		uid := appInt(row, "id")
		keyCount := keyCounts[uid]
		srcCount := srcCounts[uid]
		list = append(list, map[string]any{
			"id":         uid,
			"username":   strOf(row, "username"),
			"level":      appInt(row, "level"),
			"level_name": app.LevelName(appInt(row, "level")),
			"enabled":    appInt(row, "enabled"),
			// 贡献者标记：管理端建密钥/改档位时，前端据此把「专享」渲染成
			// 只读已勾（专享由贡献者身份派生，不可手动勾选）。
			"is_contributor": appInt(row, "is_contributor"),
			// 反代渠道创建权限（管理员逐用户开通，见 app.UserCanCreateRelaySource）
			"relay_enabled": appInt(row, "relay_enabled"),
			// 已授权的渠道白名单（逗号分隔协议 id）；前端据此回显多选框
			"relay_protocols": strOf(row, "relay_protocols"),
			"balance":         floatOfAny(row["balance"]),
			"granted_balance": floatOfAny(row["granted_balance"]),
			// 赠送余额过期时间：用户页合并财务后，这一列直接显示在列表里
			// （原来是财务页独有的字段，合并后两个页面共用同一份 users 数据）
			"granted_expire_at": nullableStrValue(row, "granted_expire_at"),
			// 字段名必须与前端 admin-users.js 读取的完全一致（key_n / source_n）。
			// 早期后端只回 keys，前端读 key_n 恒为 undefined，列表里
			// 「密钥数」「接入源」两列永远显示空——管理员以为用户没数据。
			"key_n":    keyCount,
			"source_n": srcCount,
			"keys":     keyCount, // 保留旧键名，外部脚本可能还在读
			// 额外额度标识：无额度时给空字符串，前端据此决定是否渲染徽标。
			// 字段名与 admin-users-render.js 读取键逐字一致。
			"grant_status":      grantMap[uid]["status"],
			"grant_status_name": grantMap[uid]["status_name"],
			"grant_tier_names":  grantMap[uid]["tier_names"],
			"grant_remain":      grantMap[uid]["token_remain"],
			// 免限速标记（2026-12-06）：1 = 该账号不受每分钟限速约束。
			// 前端据此渲染开关；只在个别运营/内部账号上为 1。
			"rpm_unlimited": appInt(row, "rpm_unlimited"),
			"created_at":    strOf(row, "created_at"),
		})
	}
	apiOK(w, map[string]any{"users": list})
}

// adminUsersUserCreate user_create 路由分支（从 adminUsers 拆出）
func (s *Server) adminUsersUserCreate(w http.ResponseWriter, r *http.Request) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}
	username := strings.TrimSpace(strOf(body, "username"))
	password := strOf(body, "password")
	if username == "" {
		apiErr(w, "用户名不能为空", 400)
		return
	}
	// 密码基线：复用注册校验（8 位起、含字母与数字）
	if msg := app.RegisterValidatePassword(password); msg != "" {
		apiErr(w, msg, 400)
		return
	}
	if row, _ := s.App.DB.QueryRow("SELECT id FROM users WHERE username = ?", username); row != nil {
		apiErr(w, "用户名已存在", 400)
		return
	}
	hash, herr := HashPassword(password)
	if herr != nil {
		apiErr(w, "密码哈希失败", 500)
		return
	}
	// 等级必须落在 0..LevelMax（**两级体系**，2026-12-04：0 免费 / 1 付费）。
	// 原来不校验，传 level=9 会写进库，之后 LevelName 回落「免费」
	// 而 UserAllowedTierMask 走 >= LevelPaid 分支给全档，
	// 出现「显示免费、权限却是全档」的静默错乱。
	level := appInt(body, "level")
	if level < 0 || level > app.LevelMax {
		apiErr(w, "等级超出范围", 400)
		return
	}
	_, lastID, err := s.App.DB.Exec(
		"INSERT INTO users (username, pass_hash, level, enabled) VALUES (?,?,?,1)",
		username, hash, level)
	if err != nil {
		apiErr(w, "创建失败", 500)
		return
	}
	apiOK(w, map[string]any{"id": lastID})
}

// adminUsersUserSetRelayEnabled 开通/关闭某用户的「创建反代渠道」权限
//
// 需求（2026-11-26）：用户可以先建自己的反代渠道，但**只能由管理员开通**，
// 后续演进为付费功能。开通状态存 users.relay_enabled（该列早已存在）。
//
// 安全：只接受 0/1，其余值一律夹紧——避免写入 2、-1 这类值让
// app.UserCanCreateRelaySource 的 == 1 判定失效（表现为「开了但没生效」）。
func (s *Server) adminUsersUserSetRelayEnabled(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	uid := appInt(body, "id")
	if uid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	enabled := 0
	if boolToIntVal(body["enabled"]) == 1 {
		enabled = 1
	}
	// 渠道白名单（2026-11-26 需求：「授权时多选框选择让用户使用的反代渠道」）
	//
	// 协议必须逐个校验合法性：非法值直接拒绝而不是静默丢弃——
	// 静默丢弃会让管理员以为勾上了，实际权限没生效（这类静默失败极难排查）。
	var protos []string
	if raw, ok := body["relay_protocols"]; ok && raw != nil {
		valid := app.RelayProtocols()
		seen := map[string]bool{}
		for _, p := range toStringList(raw) {
			p = strings.ToLower(strings.TrimSpace(p))
			if p == "" {
				continue
			}
			if !valid[p] {
				apiErr(w, "未知的反代渠道："+p, 400)
				return
			}
			if seen[p] {
				continue
			}
			seen[p] = true
			protos = append(protos, p)
		}
	}
	protoStr := strings.Join(protos, ",")
	// 语义收口：没选任何渠道时，总开关必须同时关掉，
	// 否则会出现「enabled=1 但白名单空」的中间态——按 UserRelayProtocols
	// 的兼容规则它会被解释成「全部渠道」，等于把权限放大而不是收回。
	if len(protos) == 0 {
		enabled = 0
	}
	affected, _, err := s.App.DB.Exec(
		"UPDATE users SET relay_enabled = ?, relay_protocols = ? WHERE id = ?",
		enabled, protoStr, uid)
	if err != nil {
		apiErr(w, "更新失败", 500)
		return
	}
	if affected == 0 {
		apiErr(w, "用户不存在", 400)
		return
	}
	// relay_enabled 存在用户行缓存里，改开关必须清缓存即时生效（缺陷 #3）。
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{
		"id": uid, "relay_enabled": enabled, "relay_protocols": protos,
	})
}

// adminUsersUserSetLevel user_set_level 路由分支（从 adminUsers 拆出）
func (s *Server) adminUsersUserSetLevel(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	uid := appInt(body, "id")
	level := appInt(body, "level")
	if uid <= 0 {
		apiErr(w, "参数错误", 400)
		return
	}
	// 等级白名单校验（0..LevelMax=3）。四级体系下 level=4 已不存在，
	// 不拦住会写出越界值，导致等级名回落「初级」而权限判定按 default 走。
	if level < 0 || level > app.LevelMax {
		apiErr(w, "等级超出范围", 400)
		return
	}
	affected, _, err := s.App.DB.Exec("UPDATE users SET level = ? WHERE id = ?", level, uid)
	if err != nil {
		apiErr(w, "更新失败", 500)
		return
	}
	if affected == 0 {
		apiErr(w, "用户不存在", 400)
		return
	}
	// 用户行缓存（user:<id>）里存着旧 level，鉴权会据此算档位/权限，
	// 不清的话改等级要等 5s TTL 才生效（缺陷 #3 的失效点补齐）。
	s.App.CacheClear("keys")
	apiOK(w, map[string]any{"level": level})
}
