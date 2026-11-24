// 用户端 API（/api/user.php?route=...）。
//
// 对齐 PHP api/user.php + api/user-routes/*：
//
//	route 查询参数分发，POST 写操作必须带 X-CSRF-Token，
//	响应统一 {"ok":true,"data":...} / {"ok":false,"error":"..."}
package httpsrv

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
)

// userRoutes 用户端路由表
var userRoutes = map[string]bool{
	"logout": true, "csrf": true, "me": true, "overview": true,
	"keys": true, "key_create": true, "key_toggle": true, "key_ds_toggle": true, "key_compat_set": true,
	"key_rep_toggle": true, "key_prefer_toggle": true, "key_tiers_update": true, "key_delete": true,
	"models": true, "sources": true,
	"source_save": true, "source_toggle": true, "source_delete": true,
	"source_fetch_models": true, "source_test": true, "source_speed_test": true, "balance": true,
	"wallet": true, "wallet_day": true, "wallet_redeem": true, "key_quota": true,
	"checkin_status": true, "checkin": true,
	// 用户文档：等级结算机制 + 错误码解释（登录后才可访问）
	"docs": true,
}

// userReadOnlyRoutes 用户端只读路由白名单（允许 GET/HEAD）。
//
// 与 adminReadOnlyRoutes 同一套收口思路：写路由必须 POST，
// 未登记的默认按写路由处理（更严格），避免 GET 绕过 CSRF。
var userReadOnlyRoutes = map[string]bool{
	"csrf": true, "me": true, "overview": true,
	"keys": true, "models": true, "sources": true, "balance": true,
	"wallet": true, "wallet_day": true, "checkin_status": true,
	"docs": true,
}

// publicUserRoutes 无需登录的路由
var publicUserRoutes = map[string]bool{
	"login": true, "register": true, "register_status": true,
}

// handleUserAPI 用户端 API 入口
func (s *Server) handleUserAPI(w http.ResponseWriter, r *http.Request) {
	route := strings.TrimSpace(r.URL.Query().Get("route"))

	// 自用模式：被下线的功能一律 404（2026-11-23）
	//
	// 必须放在**任何鉴权判断之前**：这样未登录探测与已登录调用得到的
	// 都是同一个 404，不会因为「未登录返回 401、已登录返回 200」而让人
	// 推断出「这个接口存在，只是需要登录」。
	//
	// 用 404 而非 403：403 表示「存在但无权」，等于承认余额/注册体系还在。
	// 注意不能走 apiErr：它会把 404 改写成 400（见 apiErr 注释），而 400
	// 意味着「参数不对、接口还在」，同样露端倪。这里直接写 404。
	if s.selfUseShrink(r) && app.SelfUseHidesRoute(route) {
		writeJSON(w, 404, errBody{OK: false, Error: "未知接口: " + route})
		return
	}

	// 公开路由
	if publicUserRoutes[route] {
		s.userPublicRoute(w, r, route)
		return
	}
	if !userRoutes[route] {
		// 与自用模式隐藏路由**同形状**：两者必须完全一致，否则探测者能
		// 用「哪个返回 400、哪个返回 404」区分出「被隐藏的旧接口」。
		writeJSON(w, 404, errBody{OK: false, Error: "未知接口: " + route})
		return
	}

	sess, _, ok := s.currentSession(r, "user")
	if !ok {
		apiErr(w, "未登录", 401)
		return
	}
	// 方法收口：写路由必须 POST（只读白名单除外），杜绝 GET 绕过 CSRF
	if !requireWriteMethod(w, r, route, userReadOnlyRoutes) {
		return
	}
	// 写操作必须校验 CSRF
	if !checkCSRF(r, sess) {
		apiErr(w, "CSRF 校验失败，请刷新页面重试", 403)
		return
	}

	user, err := s.App.UserByID(sess.UID)
	if err != nil || user == nil {
		apiErr(w, "账号已失效，请重新登录", 401)
		return
	}

	switch route {
	case "logout":
		s.sess.del(sessionID(r, "user"))
		clearSessionCookie(w, r, "user")
		apiOK(w, map[string]any{})

	case "csrf":
		apiOK(w, map[string]any{"token": sess.CSRF})

	case "me", "overview":
		s.userProfile(w, r, route, sess, user)

	case "docs":
		s.userDocs(w, r)

	case "keys", "key_create", "key_toggle", "key_ds_toggle", "key_compat_set", "key_rep_toggle",
		"key_prefer_toggle", "key_tiers_update", "key_delete", "key_quota":
		s.userKeys(w, r, route, sess, user)

	case "models", "sources":
		s.userSourcesList(w, r, route, sess, user)

	case "source_save", "source_toggle", "source_delete":
		s.userSourceManage(w, r, route, sess, user)

	case "source_fetch_models", "source_test", "source_speed_test", "balance":
		s.userSourceProbe(w, r, route, sess, user)

	case "wallet", "wallet_day", "wallet_redeem", "checkin_status", "checkin":
		s.userWallet(w, r, route, sess, user)

	default:
		apiErr(w, "接口尚未迁移到 Go 实现: "+route, 503)
	}
}

// userPublicRoute 公开路由（登录/注册）
// verifyUserCredential 校验用户账号密码。
//
// 返回值语义与 verifyAdminCredential 一致（管理端/用户端各留一份，避免跨文件耦合）：
//   - ok=true            → 认证通过
//   - ok=false, err=nil  → 账号不存在 / 已停用 / 密码不匹配（真正的 401）
//   - err!=nil           → 数据库不可用等基础设施故障（500，且不计失败次数）
//
// 关联：userPublicRoute 的 login 分支、password.Verify（Argon2id/bcrypt 自动识别）。
func (s *Server) verifyUserCredential(r *http.Request, username, pass string) (map[string]any, bool, error) {
	row, qerr := s.App.DB.QueryRow(
		"SELECT id, username, pass_hash, level, enabled FROM users WHERE username = ? LIMIT 1", username)
	if qerr == mydb.ErrNoRows {
		return nil, false, nil
	}
	if qerr != nil {
		logErr("user_login", r, "查询用户账号失败（数据库不可用）", qerr)
		return nil, false, qerr
	}
	if appInt(row, "enabled") != 1 {
		return row, false, nil // 已停用按认证失败处理，不暴露「账号存在但被禁用」
	}
	verified, verr := VerifyPassword(strOf(row, "pass_hash"), pass)
	if verr != nil {
		logErr("user_login", r, "用户密码哈希无法解析", verr)
		return row, false, nil
	}
	return row, verified, nil
}

func (s *Server) userPublicRoute(w http.ResponseWriter, r *http.Request, route string) {
	switch route {
	case "login":
		if r.Method != http.MethodPost {
			apiErr(w, "仅支持 POST", 405)
			return
		}
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		username := strings.TrimSpace(strOf(body, "username"))
		passwordPlain := strOf(body, "password")

		// 登录失败限速（15 分钟窗口，≥5 次锁定）
		ip := clientIP(r)
		if s.throttleLocked("user", ip) {
			apiErr(w, "尝试过于频繁，请 15 分钟后再试", 429)
			return
		}
		u, okAuth, authErr := s.verifyUserCredential(r, username, passwordPlain)
		if authErr != nil {
			// 与管理员登录同一原则：数据库故障 ≠ 密码错，不能回 401 掩盖故障
			apiErr(w, "服务暂时不可用，请稍后重试", 500)
			return
		}
		if !okAuth {
			s.throttleFail("user", ip)
			apiErr(w, "用户名或密码错误", 401)
			return
		}
		s.throttleClear("user", ip)

		_, id := s.sess.create(appInt(u, "id"), strOf(u, "username"), "user")
		setSessionCookie(w, r, "user", id)
		apiOK(w, map[string]any{"user": map[string]any{
			"id": appInt(u, "id"), "username": strOf(u, "username"), "level": appInt(u, "level"),
		}})

	case "register", "register_status":
		// 注册开关（settings.register_enabled，默认关闭）
		enabled := s.App.SettingGet("register_enabled", "0") == "1"
		if route == "register_status" {
			apiOK(w, map[string]any{"enabled": enabled})
			return
		}
		if !enabled {
			apiErr(w, "注册已关闭", 403)
			return
		}
		apiErr(w, "注册接口迁移中", 503)

	default:
		apiErr(w, "未知接口", 404)
	}
}

// userProfile 个人信息与统计
func (s *Server) userProfile(w http.ResponseWriter, r *http.Request, route string, sess *session, user map[string]any) {
	uid := appInt(user, "id")

	switch route {
	case "me":
		// 今日 token 统计：读日汇总表（清空明细后今日数字仍在，只滞后一分钟）
		row, _ := s.App.DB.QueryRow(
			`SELECT COALESCE(SUM(prompt_tokens),0) p, COALESCE(SUM(cached_tokens),0) cached,
			        COALESCE(SUM(completion_tokens),0) c,
			        COALESCE(SUM(ok_n),0) ok_n, COALESCE(SUM(fail_n),0) fail_n
			 FROM usage_daily WHERE user_id = ? AND day = CURDATE()`, uid)
		prompt := intOfAny(row, "p")
		cached := intOfAny(row, "cached")
		completion := intOfAny(row, "c")
		// 今日请求数含失败：用户关心的是「我发了多少次」，不是「成功几次」
		usedToday := intOfAny(row, "ok_n") + intOfAny(row, "fail_n")

		// 今日消费
		costRow, _ := s.App.DB.QueryRow(
			`SELECT COALESCE(SUM(-amount),0) s FROM balance_logs
			 WHERE user_id = ? AND type = 'consume' AND created_at >= CURDATE()`, uid)
		todaySpent := floatOfAny(costRow["s"])

		keyCount := 0
		if kr, err := s.App.DB.QueryRow("SELECT COUNT(*) c FROM client_keys WHERE user_id = ?", uid); err == nil {
			keyCount = intOfAny(kr, "c")
		}

		hitRate := 0.0
		if prompt > 0 {
			hitRate = app.RoundTo(float64(cached)/float64(prompt)*100, 1)
		}

		// 余额预警（2026-11-24 第7条）：近 7 天平均日消费 → 预计还能用几天。
		//
		// 为什么用 7 天均值而不是「今天消费」：单日波动太大（周末不调用、
		// 某天大任务），用今天推算会让预警数字天天跳；7 天均值更稳定。
		// 口径与 overview 的消费来源一致（balance_logs 的 consume 流水），
		// 避免「预警算出来的钱」与「钱包页看到的消费」对不上。
		//
		// 窗口必须是「含今天在内的 7 个自然日」= INTERVAL 6 DAY。
		// 写成 INTERVAL 7 DAY 时，条件覆盖的是 7 天前 00:00 至今，实际是 8 天，
		// 却仍除以 7，日均会被系统性放大 → days_left 偏小 → 用户看到偏悲观的
		// 「还能用几天」。overview 的消费曲线用的是 INTERVAL 6 DAY，这里必须对齐。
		avg7 := 0.0
		if cr, err := s.App.DB.QueryRow(
			`SELECT COALESCE(SUM(-amount),0) s FROM balance_logs
			 WHERE user_id = ? AND type = 'consume'
			   AND created_at >= DATE_SUB(CURDATE(), INTERVAL 6 DAY)`, uid); err == nil {
			// 金额一律走 moneyOf：floatOfAny 会吞掉负号（见 overview 里的同类注释），
			// 一旦有人把 SUM(-amount) 改成 SUM(amount)，扣费就会被读成收入。
			avg7 = moneyOf(cr["s"]) / 7
		}
		balance := moneyOf(user["balance"])
		// 预计可用天数：日均消费为 0（还没用过）时不推算，返回 -1 表示「无法预估」
		daysLeft := -1.0
		if avg7 > 0 {
			daysLeft = app.RoundTo(balance/avg7, 1)
		}

		level := appInt(user, "level")
		apiOK(w, map[string]any{
			"id":              uid,
			"username":        strOf(user, "username"),
			"level":           level,
			"level_name":      app.LevelName(level),
			// 额外额度（用户端展示）：只暴露「能用什么、还剩多少」，
			// 不暴露内部 id 与扣费模式原始枚举（用 name 文案代替）
			"extra": s.selfGrantView(r, uid),
			// 可建密钥的档位掩码：等级 ∪ 有效额外额度。
			// 前端建密钥弹窗据此渲染复选框——不返回这个字段的话，
			// 用户明明有额外档位却看不到那几个勾选框（前端只有 KeyTiers 的
			// 纯等级掩码可用），功能等于对用户不可见。
			"tier_mask": s.App.EffectiveUserTierMaskFor(uid, level),
			// 等级结算机制说明：由后端下发而不是前端硬编码，
			// 这样调价/调倍率时只改一处，用户看到的永远与后端一致
			"billing": s.levelBillingDoc(r),
			"keys":            keyCount,
			// 今日请求数：原先是 ClientUsedToday(0) 占位（恒为「0 号密钥」的计数，
			// 对用户永远是 0）。改读日汇总表，口径与「今日 Token」一致，
			// 且清空明细后依然有值。
			"used_today":      usedToday,
			"today_cached":    cached,
			"today_uncached":  app.MaxInt(0, prompt-cached),
			// 输出 token（2026-11-24）：概览页「命中率卡片」要分三项展示
			// 命中/未命中/输出。此前只回了总量，前端只能拿「总量-输入」倒推，
			// 一旦口径有偏差就会显示错误数字——显式回传，前端不再自己算。
			"today_completion": completion,
			"today_hit_rate":  hitRate,
			"today_spent":     todaySpent,
			"today_tokens":    prompt + completion,
			"balance":         floatOfAny(user["balance"]),
			"granted_balance": floatOfAny(user["granted_balance"]),
			// 反代权限：等级>=4 或持有有效反代额度（额度用完自动变 false）
			"can_relay": s.App.UserRelayAllowed(uid),
			// 余额预警（第7条）：近 7 天日均消费 + 预计可用天数
			// days_left = -1 表示「无法预估」（近 7 天没有消费记录）
			"avg_spent_7d": app.RoundTo(avg7, 4),
			"days_left":    daysLeft,
		})

	case "overview":
		// 近 7 天用量：读日汇总表（usage_daily），不再聚合 request_logs 明细。
		//
		// 为什么必须换源：明细被管理员清理后，用户这边近 7 天曲线会整片空白，
		// 而「我用过多少」属于用户侧的历史事实，不该因为后台清日志而消失。
		// 汇总表按 (day, user_id, source_id) 存，这里按 user_id 过滤后按天求和，
		// 因此仍然**只包含该用户自己**的数据（水平隔离由 SQL 条件保证）。
		rows, _ := s.App.DB.Query(
			`SELECT day d, COALESCE(SUM(ok_n),0) req,
			        COALESCE(SUM(prompt_tokens + completion_tokens),0) tok,
			        COALESCE(SUM(cached_tokens),0) cached,
			        COALESCE(SUM(prompt_tokens),0) prompt
			 FROM usage_daily
			 WHERE user_id = ? AND day >= DATE_SUB(CURDATE(), INTERVAL 6 DAY)
			 GROUP BY day ORDER BY d ASC`, uid)
		useByDay := map[string]map[string]any{}
		for _, row := range rows {
			useByDay[strOf(row, "d")] = row
		}
		// 消费仍读 balance_logs：它是计费流水的权威来源，本来就不随日志清理删除，
		// 且金额只有这一份，不另存副本以免与账目对不上。
		costRows, _ := s.App.DB.Query(
			`SELECT DATE(created_at) d, COALESCE(SUM(-amount),0) cost FROM balance_logs
			 WHERE user_id = ? AND type = 'consume' AND created_at >= DATE_SUB(CURDATE(), INTERVAL 6 DAY)
			 GROUP BY DATE(created_at)`, uid)
		costByDay := map[string]float64{}
		for _, row := range costRows {
			// 金额必须用 moneyOf（strconv.ParseFloat）而不是 floatOfAny：
			// floatOfAny 遇 '-' 直接跳过符号，把负数读成正数。
			// 当前 SQL 写的是 SUM(-amount)（已是正数）所以暂未出错，
			// 但只要有人把表达式改成 SUM(amount)，扣费就会变成「收入」。
			costByDay[strOf(row, "d")] = moneyOf(row["cost"])
		}
		// 近 7 天（含今天）逐日填充，缺失日补零
		now := s.App.Now()
		days := make([]map[string]any, 0, 7)
		for i := 6; i >= 0; i-- {
			d := now.AddDate(0, 0, -i).Format("2006-01-02")
			u := useByDay[d]
			days = append(days, map[string]any{
				"date":     d,
				"requests": intOfAny(u, "req"),
				"tokens":   intOfAny(u, "tok"),
				"cached":   intOfAny(u, "cached"),
				"prompt":   intOfAny(u, "prompt"),
				// 输入·未命中 = 输入 - 命中（下限 0，防脏数据为负）。
				// 前端图表按「命中/未命中/输出」三条线画，与后台看板口径一致。
				"uncached": app.MaxInt(0, intOfAny(u, "prompt")-intOfAny(u, "cached")),
				"completion": intOfAny(u, "tok") - intOfAny(u, "prompt"),
				"cost":     costByDay[d],
			})
		}
		apiOK(w, map[string]any{
			"days": days,
			"model_rank": s.userModelRank(uid, 7, 6),
			"recent":     s.userRecentCalls(uid, 8),
		})
	}
}

// userModelRank 我近 N 天最常用的模型排行（第7条）
//
// 读 usage_daily_model（日期×用户×模型），按 token 降序取前 limit 个。
// 为什么按 token 而不是次数排：用户关心「哪个模型最费」，次数多但都是
// 短请求的模型并不消耗额度，按次数排会得到误导性结论。
// 返回里同时带次数，前端可一并展示。
func (s *Server) userModelRank(uid, days, limit int) []map[string]any {
	rows, _ := s.App.DB.Query(
		`SELECT model,
		        COALESCE(SUM(n),0) n,
		        COALESCE(SUM(prompt_tokens + completion_tokens),0) tok
		 FROM usage_daily_model
		 WHERE user_id = ? AND model <> ''
		   AND day >= DATE_SUB(CURDATE(), INTERVAL ? DAY)
		 GROUP BY model
		 ORDER BY tok DESC, n DESC LIMIT ?`, uid, days-1, limit)
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"model": strOf(row, "model"),
			"n":     intOfAny(row, "n"),
			"tok":   intOfAny(row, "tok"),
		})
	}
	return out
}

// userRecentCalls 我最近的调用明细（第7条）
//
// 读 request_logs 取最近 limit 条。这里**必须**限定 user_id——
// 明细表是全站共用的，忘记加条件就是把所有人的调用记录泄露给任意用户。
// 关联 client_keys 取得 user_id，并对密钥授权范围不做任何放宽。
//
// 注意：明细会被管理员清理（logs_purge），因此这只是「最近记录」，
// 历史统计以 usage_daily 为准，两者语义不同，不能互相替代。
func (s *Server) userRecentCalls(uid, limit int) []map[string]any {
	rows, _ := s.App.DB.Query(
		`SELECT r.created_at t, r.model model, r.status st, r.response_ms ms,
		        r.prompt_tokens pt, r.completion_tokens ct, r.cached_tokens cache,
		        COALESCE(s.name,'') src
		 FROM request_logs r
		 JOIN client_keys k ON k.id = r.client_key_id
		 LEFT JOIN api_sources s ON s.id = r.source_id
		 WHERE k.user_id = ?
		 ORDER BY r.id DESC LIMIT ?`, uid, limit)
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		pt := intOfAny(row, "pt")
		ct := intOfAny(row, "ct")
		out = append(out, map[string]any{
			"time":   strOf(row, "t"),
			"model":  strOf(row, "model"),
			"ok":     intOfAny(row, "st") == 1,
			"ms":     intOfAny(row, "ms"),
			"tokens": pt + ct,
			"cached": intOfAny(row, "cache"),
			"source": strOf(row, "src"),
		})
	}
	return out
}

// userKeys 密钥管理
func (s *Server) userKeys(w http.ResponseWriter, r *http.Request, route string, sess *session, user map[string]any) {
	uid := appInt(user, "id")
	level := appInt(user, "level")

	switch route {
	case "keys":
		rows, err := s.App.DB.Query(
			`SELECT id, name, LEFT(key_value, 12) prefix, key_type, key_tiers, enabled, ds_opt, rep_detect,
			        daily_limit, quota_limit, quota_used, request_count, prefer, compat_json, created_at
			 FROM client_keys WHERE user_id = ? ORDER BY id DESC`, uid)
		if err != nil {
			apiErr(w, "查询失败", 500)
			return
		}
		list := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			list = append(list, map[string]any{
				"id":            appInt(row, "id"),
				"name":          strOf(row, "name"),
				"key_preview":   "已创建（明文仅创建时显示一次）",
				"key_type":      nullableInt(row, "key_type"),
				"key_tiers":     appInt(row, "key_tiers"),
				"enabled":       appInt(row, "enabled"),
				"ds_opt":        appInt(row, "ds_opt"),
				"rep_detect":    appInt(row, "rep_detect"),
				"daily_limit":   appInt(row, "daily_limit"),
				"quota_limit":   floatOfAny(row["quota_limit"]),
				"quota_used":    floatOfAny(row["quota_used"]),
				"request_count": appInt(row, "request_count"),
				"prefer":        strOf(row, "prefer"),
				// 字段兼容策略：前端据此显示「仅转换 / 转换+保底 / 原样透传」，
				// 未配置时回落到 convert_only（= 仅转换，转不了原样发送）
				"compat":        compatOfRow(row),
				"created_at":    strOf(row, "created_at"),
			})
		}
		apiOK(w, map[string]any{"keys": list, "level": level})

	case "key_create":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		name := strings.TrimSpace(strOf(body, "name"))
		if name == "" {
			apiErr(w, "请填写密钥名称", 400)
			return
		}
		// 密钥明文：sk- + 32 位随机
		plain := "sk-" + randomHex(48)
		keyHash := app.HashKey(plain)

		// 档位：用户等级 + 额外额度共同决定可创建范围
		//
		// 用 EffectiveUserTierMaskFor 而不是 UserAllowedTierMask：
		// 持有有效额外额度的用户（免费→高级等）在这里才能勾到高档位。
		// 额度用尽/过期后该函数自动回到纯等级掩码，已建好的密钥在运行时
		// 由 EffectiveTierMask 裁剪回落，不需要回来改密钥。
		mask := appInt(body, "key_tiers")
		allowed := s.App.EffectiveUserTierMaskFor(uid, level)
		// 反代标记：必须显式读 body.key_type。
		//
		// 曾经这里完全不读 key_type，只按 mask 推导类型：
		//     keyType := app.KeyTypeFromMask(mask)
		// 前端勾「反代渠道」发的是 {"key_type":6} 且纯反代不带 key_tiers，
		// 于是 mask=0 → 被下面 `if mask == 0 { mask = allowed }` 补成该等级的最大掩码
		// → KeyTypeFromMask(15) = 5（全权限），key_type=6 被彻底丢掉。
		//
		// 后果是**提权**：用户点「反代渠道」得到一把 key_type=5 的全权限密钥。
		// 而 SourceAllowedFor 对 key_type=5 是「反代源和普通源全放行」
		// （见 internal/app/sources.go 的 relay 分支），比真正的反代密钥(6)权限更大
		// ——6 走普通源时还受 tierMask 限制，5 连这层限制都绕过。
		isRelay := false
		if v, ok := body["key_type"]; ok && v != nil && appInt(body, "key_type") == app.KEYTypeRelay {
			isRelay = true
		}
		// 反代等级门槛：前端用 me.can_relay（level >= 4）控制勾选框是否渲染，
		// 但前端可见性不是权限——后端必须独立校验，否则直接构造请求即可绕过。
		if isRelay && !s.App.UserRelayAllowed(uid) {
			apiErr(w, "当前等级不能创建反代渠道密钥", 403)
			return
		}
		if mask == 0 {
			// 纯反代密钥：掩码就该是 0（不授权任何公共档位），
			// 不能再补成 allowed，否则等于顺手送了一份档位权限。
			if !isRelay {
				mask = allowed
			}
		}
		if mask&^allowed != 0 {
			apiErr(w, "所选档位超出你的等级权限", 403)
			return
		}
		keyType := app.KeyTypeFromMask(mask)
		if isRelay {
			keyType = app.KEYTypeRelay
		}
		_, _, err = s.App.DB.Exec(
			`INSERT INTO client_keys (user_id, name, key_value, key_type, key_tiers, enabled, ds_opt, rep_detect, daily_limit, prefer)
			 VALUES (?,?,?,?,?,1,?,?,?,?)`,
			uid, name, keyHash, keyType, mask,
			appInt(body, "ds_opt"), appInt(body, "rep_detect"), appInt(body, "daily_limit"),
			defaultStr(strOf(body, "prefer"), "chat"))
		if err != nil {
			apiErr(w, "创建失败", 500)
			return
		}
		s.App.CacheClear("keys")
		apiOK(w, map[string]any{"key": plain, "key_tiers": mask, "key_type": keyType})

	case "key_toggle", "key_ds_toggle", "key_rep_toggle", "key_prefer_toggle":
		body, _ := decodeJSONBody(r)
		keyID := appInt(body, "id")
		if keyID <= 0 {
			apiErr(w, "参数错误", 400)
			return
		}
		// 归属校验：只能操作自己的密钥
		row, err := s.App.DB.QueryRow("SELECT id FROM client_keys WHERE id = ? AND user_id = ?", keyID, uid)
		if err != nil || row == nil {
			apiErr(w, "密钥不存在", 404)
			return
		}
		var col string
		var val any
		switch route {
		case "key_toggle":
			col, val = "enabled", appInt(body, "enabled")
		case "key_ds_toggle":
			col, val = "ds_opt", appInt(body, "value")
		case "key_rep_toggle":
			col, val = "rep_detect", appInt(body, "value")
		case "key_prefer_toggle":
			p := defaultStr(strOf(body, "value"), "chat")
			if p != "chat" && p != "coding" {
				apiErr(w, "prefer 取值必须是 chat 或 coding", 400)
				return
			}
			col, val = "prefer", p
		}
		s.App.DB.Exec("UPDATE client_keys SET "+col+" = ? WHERE id = ?", val, keyID)
		s.App.CacheClear("keys")
		apiOK(w, map[string]any{})

	case "key_compat_set":
		// 设置密钥的字段兼容策略
		//
		// 背景：上游不支持某字段（如思考控制）时，网关要么报错、要么转换、
		// 要么舍弃。到底选哪个由管理员/用户在密钥上决定，不能悄悄替用户决定
		// ——静默舍弃会让客户端拿到与预期相反的结果（要关思考却拿到思考结果）。
		body, _ := decodeJSONBody(r)
		keyID := appInt(body, "id")
		if keyID <= 0 {
			apiErr(w, "参数错误：缺少密钥 ID", 400)
			return
		}
		// 归属校验：只能改自己的密钥
		row, err := s.App.DB.QueryRow("SELECT id FROM client_keys WHERE id = ? AND user_id = ?", keyID, uid)
		if err != nil || row == nil {
			apiErr(w, "密钥不存在", 404)
			return
		}
		mode := strings.ToLower(strings.TrimSpace(strOf(body, "mode")))
		if !validCompatMode(mode) {
			apiErr(w, "mode 取值必须是 passthrough / convert_only / ensure", 400)
			return
		}
		// fields：逐字段覆盖，形如 {"thinking":"drop"}
		fields := map[string]string{}
		if raw, ok := body["fields"].(map[string]any); ok {
			for k, v := range raw {
				sv, _ := v.(string)
				sv = strings.ToLower(strings.TrimSpace(sv))
				if sv == "" {
					continue
				}
				if !validCompatMode(sv) {
					apiErr(w, "字段 "+k+" 的策略取值必须是 passthrough / convert_only / ensure", 400)
					return
				}
				fields[strings.ToLower(strings.TrimSpace(k))] = sv
			}
		}
		payload := map[string]any{"mode": mode, "fields": fields}
		raw, _ := json.Marshal(payload)
		if _, _, err := s.App.DB.Exec("UPDATE client_keys SET compat_json = ? WHERE id = ?", string(raw), keyID); err != nil {
			apiErr(w, "保存失败："+err.Error(), 500)
			return
		}
		s.App.CacheClear("keys")
		apiOK(w, map[string]any{"mode": mode, "fields": fields})

	case "key_delete":
		body, _ := decodeJSONBody(r)
		keyID := appInt(body, "id")
		affected, _, err := s.App.DB.Exec("DELETE FROM client_keys WHERE id = ? AND user_id = ?", keyID, uid)
		if err != nil || affected == 0 {
			apiErr(w, "密钥不存在或无权删除", 404)
			return
		}
		s.App.CacheClear("keys")
		apiOK(w, map[string]any{})

	case "key_tiers_update":
		body, _ := decodeJSONBody(r)
		keyID := appInt(body, "id")
		newMask := appInt(body, "key_tiers")
		row, err := s.App.DB.QueryRow("SELECT id, key_tiers, key_type FROM client_keys WHERE id = ? AND user_id = ?", keyID, uid)
		if err != nil || row == nil {
			apiErr(w, "密钥不存在", 404)
			return
		}
		curMask := appInt(row, "key_tiers")
		allowed := s.App.EffectiveUserTierMaskFor(uid, level)
		// 允许保留历史已授过、按新规则超出等级的位，只禁止新增越权档位
		if (newMask &^ (allowed | curMask)) != 0 {
			apiErr(w, "所选档位超出你的等级权限", 403)
			return
		}
		keyType := app.KeyTypeFromMask(newMask)
		// 反代标记的增删由前端显式控制：
		//   - 传了 key_type=6 → 设为反代
		//   - 传了 key_type 且非 6 → 取消反代（按掩码推导普通类型）
		//   - 没传 key_type → 保持原状（原为反代则仍是反代）
		//
		// 此前无条件「原为反代就保持 6」，导致用户端取消反代勾选永远不生效，
		// 只能找管理员在管理端改。
		//
		// 安全要点：**不能直接采信客户端传的 key_type**。曾经这里写的是
		//     keyType = appInt(body, "key_type")
		// 即任意值原样入库——用户传 key_type=5 就把自己的密钥提成全权限
		// （SourceAllowedFor 对 5 全放行，连档位限制都绕过）。
		// 现在只接受两种输入：6（反代）或「非 6 的任意值」→ 一律按掩码重新推导，
		// 客户端无权指定 5 这种高权限类型。
		if v, ok := body["key_type"]; ok && v != nil {
			if appInt(body, "key_type") == app.KEYTypeRelay {
				if !s.App.UserRelayAllowed(uid) {
					apiErr(w, "当前等级不能使用反代渠道", 403)
					return
				}
				keyType = app.KEYTypeRelay
			}
			// 非 6：保持上面按掩码推导的结果，忽略客户端给的具体值
		} else if curType := nullableInt(row, "key_type"); curType != nil && *curType == app.KEYTypeRelay {
			keyType = app.KEYTypeRelay
		}
		s.App.DB.Exec("UPDATE client_keys SET key_tiers = ?, key_type = ? WHERE id = ?", newMask, keyType, keyID)
		s.App.CacheClear("keys")
		apiOK(w, map[string]any{"key_tiers": newMask, "key_type": keyType})

	case "key_quota":
		body, _ := decodeJSONBody(r)
		keyID := appInt(body, "id")
		row, err := s.App.DB.QueryRow(
			"SELECT id, quota_limit, quota_used FROM client_keys WHERE id = ? AND user_id = ?", keyID, uid)
		if err != nil || row == nil {
			apiErr(w, "密钥不存在", 404)
			return
		}
		// 传了 quota_limit 就写库，否则只读。
		//
		// 此前这里只读不写：前端 openQuota() 保存后提示「已更新封顶」，
		// 实际什么都没改（静默失败）。改成读写同路由，避免再新增一个路由。
		// 归属校验已在上面用 user_id 条件完成，不会越权改他人密钥。
		if v, ok := body["quota_limit"]; ok {
			limit := floatOfAny(v)
			if limit < 0 {
				apiErr(w, "封顶金额不能为负", 400)
				return
			}
			if _, _, err := s.App.DB.Exec(
				"UPDATE client_keys SET quota_limit = ? WHERE id = ? AND user_id = ?",
				limit, keyID, uid); err != nil {
				apiErr(w, "保存失败", 500)
				return
			}
			// 必须清缓存：封顶检查读的是缓存里的 quota_limit，
			// 不清会让新值滞后一个 TTL 才生效。
			s.App.CacheClear("keys")
			apiOK(w, map[string]any{
				"quota_limit": limit,
				"quota_used":  floatOfAny(row["quota_used"]),
			})
			return
		}
		apiOK(w, map[string]any{
			"quota_limit": floatOfAny(row["quota_limit"]),
			"quota_used":  floatOfAny(row["quota_used"]),
		})
	}
}

// userSourcesList 用户端源列表与模型列表
func (s *Server) userSourcesList(w http.ResponseWriter, r *http.Request, route string, sess *session, user map[string]any) {
	uid := appInt(user, "id")
	if route == "models" {
		rows := s.App.ModelsList(nil, &uid, nil, "chat")
		apiOK(w, map[string]any{"models": rows})
		return
	}
	// sources：**只返回本人自有源**。
	//
	// 曾经这里用 SourcesForUser(&uid) 返回「本人源 + 全部全局源」，本意是让用户
	// 看到自己能用到哪些渠道。这是越权泄露：全局源是管理员后台建的（user_id IS NULL），
	// 里面带着上游 base_url、真实模型名、model_map、model_aliases 等后台核心配置，
	// 普通用户打开「我的 API 源」就能看到管理端的整套渠道清单。
	// 而且前端对全局源没有任何可操作项（编辑/测试/删除都会因归属校验失败），
	// 说明它们本就不该出现在这个页面。宁可少给，不可多给。
	rows := s.App.OwnSources(&uid)
	out := make([]map[string]any, 0, len(rows))
	for _, src := range rows {
		out = append(out, map[string]any{
			"id":            appInt(src, "id"),
			"name":          strOf(src, "name"),
			"base_url":      strOf(src, "base_url"),
			"protocol":      strOf(src, "protocol"),
			"models":        strOf(src, "models"),
			"vision_models": strOf(src, "vision_models"),
			"model_map":     strOf(src, "model_map"),
			"model_aliases": strOf(src, "model_aliases"),
			"tier":          appInt(src, "tier"),
			"status":        appInt(src, "status"),
			"priority":      appInt(src, "priority"),
			"is_own":        intOfAny(src, "user_id") == uid,
			// 反代判定由后端单一来源给出，前端不再镜像协议表。
			// 必须真的返回：前端过滤器写的是 `!s.is_relay`，字段缺失时
			// undefined 恒为假值 → 过滤等于没生效，反代源照样列出。
			"is_relay": app.RelayProtocols()[strOf(src, "protocol")],
		})
	}
	apiOK(w, map[string]any{"sources": out})
}

// userSourceManage 用户自有源的增删改
func (s *Server) userSourceManage(w http.ResponseWriter, r *http.Request, route string, sess *session, user map[string]any) {
	uid := appInt(user, "id")
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求体必须是合法的 JSON", 400)
		return
	}

	switch route {
	case "source_save":
		keysIn, _ := body["keys"].([]any)
		keys := make([]app.SourceKeyInput, 0, len(keysIn))
		for _, k := range keysIn {
			km, ok := k.(map[string]any)
			if !ok {
				continue
			}
			keys = append(keys, app.SourceKeyInput{
				ID:      appInt(km, "id"),
				Note:    strOf(km, "note"),
				Value:   strOf(km, "key_value"),
				Enabled: boolToIntVal(km["enabled"]),
			})
		}
		models := toStringList(body["models"])
		vision := toStringList(body["vision_models"])
		modelMap := toStringMap(body["model_map"])
		modelAliases := toStringMap(body["model_aliases"])
		headers := toStringMap(body["extra_headers"])

		res := s.App.SaveUserSource(app.SaveSourceInput{
			ID:           appInt(body, "id"),
			UserID:       uid,
			Name:         strOf(body, "name"),
			BaseURL:      strOf(body, "base_url"),
			Protocol:     strOf(body, "protocol"),
			BalanceURL:   strOf(body, "balance_url"),
			Priority:     appInt(body, "priority"),
			Status:       boolToIntVal(body["status"]),
			UseProxy:     boolToIntVal(body["use_proxy"]),
			Models:       models,
			VisionModels: vision,
			ModelMap:     modelMap,
			ModelAliases: modelAliases,
			ExtraHeaders: headers,
			RateLimit:    strOf(body, "rate_limit_codes"),
			Keys:         keys,
			// 用户端表单没有会话粘性/密钥独占控件：必须保持库里原值，
			// 不能让结构体零值（0=强制关闭）覆盖「跟随全局」。
			PreserveFeatureFlags: true,
		})
		if res.Err != "" {
			apiErr(w, res.Err, 400)
			return
		}
		// 别名撞车这类提醒：保存成功但别名不会生效，必须让用户看到
		out := map[string]any{"id": res.ID}
		if len(res.Warnings) > 0 {
			out["warnings"] = res.Warnings
		}
		apiOK(w, out)

	case "source_toggle":
		msg := s.App.ToggleUserSource(appInt(body, "id"), uid, boolToIntVal(body["status"]))
		if msg != "" {
			apiErr(w, msg, 404)
			return
		}
		apiOK(w, map[string]any{})

	case "source_delete":
		msg := s.App.DeleteUserSource(appInt(body, "id"), uid)
		if msg != "" {
			apiErr(w, msg, 404)
			return
		}
		apiOK(w, map[string]any{})
	}
}

// toStringList 任意数组 → []string
func toStringList(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return []string{}
	}
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// toStringMap 任意对象或 JSON 文本 → map[string]string
func toStringMap(v any) map[string]string {
	out := map[string]string{}
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if s, ok := val.(string); ok {
				out[k] = s
			}
		}
	case string:
		var m map[string]any
		if json.Unmarshal([]byte(x), &m) == nil {
			for k, val := range m {
				if s, ok := val.(string); ok {
					out[k] = s
				}
			}
		}
	}
	return out
}

// boolToIntVal 任意真值 → 0/1
func boolToIntVal(v any) int {
	switch x := v.(type) {
	case bool:
		if x {
			return 1
		}
	case float64:
		if x != 0 {
			return 1
		}
	case int64:
		if x != 0 {
			return 1
		}
	case string:
		if x == "1" || x == "true" {
			return 1
		}
	}
	return 0
}

// userWallet 钱包、卡密、签到
func (s *Server) userWallet(w http.ResponseWriter, r *http.Request, route string, sess *session, user map[string]any) {
	uid := appInt(user, "id")

	switch route {
	case "wallet":
		// 组装在 userwallet.go：需要按 PHP 契约输出 spent/days/logs 全套字段
		page := app.AtoiSafe(r.URL.Query().Get("page"))
		data, err := s.walletPayload(uid, r.URL.Query().Get("mode"), page)
		if err != nil {
			apiErr(w, "查询失败", 500)
			return
		}
		apiOK(w, data)

	case "checkin_status":
		amt, done := s.App.CheckinToday(uid)
		min, max := s.App.CheckinRange()
		apiOK(w, map[string]any{
			"enabled": s.App.CheckinEnabled(),
			"done":    done,
			"amount":  amt,
			"range":   []float64{min, max},
		})

	case "checkin":
		if r.Method != http.MethodPost {
			apiErr(w, "仅支持 POST", 405)
			return
		}
		if s.throttleLocked("checkin", clientIP(r)) {
			apiErr(w, "签到尝试过于频繁，请 15 分钟后再试", 429)
			return
		}
		res := s.App.CheckinDo(uid)
		if !res.OK {
			s.throttleFail("checkin", clientIP(r))
			switch res.Reason {
			case "disabled":
				apiErr(w, "签到功能未开启", 403)
			case "done":
				apiErr(w, "今天已经签过到啦，明天再来吧", 400)
			default:
				apiErr(w, "签到配置未生效，请联系管理员", 400)
			}
			return
		}
		s.throttleClear("checkin", clientIP(r))
		apiOK(w, map[string]any{"amount": res.Amount})

	case "wallet_redeem":
		if r.Method != http.MethodPost {
			apiErr(w, "仅支持 POST", 405)
			return
		}
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		if s.throttleLocked("redeem", clientIP(r)) {
			apiErr(w, "兑换尝试过于频繁，请 15 分钟后再试", 429)
			return
		}
		res := s.App.RedeemTry(strOf(body, "code"), uid, clientIP(r))
		if !res.OK {
			s.throttleFail("redeem", clientIP(r))
			apiErr(w, app.RedeemFailText(res.Reason), 400)
			return
		}
		s.throttleClear("redeem", clientIP(r))
		// 重新取余额
		u2, _ := s.App.UserByID(uid)
		apiOK(w, map[string]any{
			"amount":  res.Amount,
			"balance": floatOfAny(u2["balance"]),
			"granted": floatOfAny(u2["granted_balance"]),
		})

	case "wallet_day":
		date := strings.TrimSpace(r.URL.Query().Get("date"))
		// 必须按真实日历校验：只查位数与分隔符会放过 "2026-13-99"（13 月 99 日），
		// 那样 SQL 里 DATE(created_at)= '2026-13-99' 恒为假，前端会以为「当天没有记录」
		// 而不是提示日期非法。同时保证拼进 SQL 的只有合法日期形态。
		if _, terr := time.ParseInLocation("2006-01-02", date, s.App.Loc()); terr != nil {
			apiErr(w, "日期格式不正确", 400)
			return
		}
		page := app.AtoiSafe(r.URL.Query().Get("page"))
		if page < 1 {
			page = 1
		}
		per := 20
		total := 0
		if row, err := s.App.DB.QueryRow(
			"SELECT COUNT(*) c FROM balance_logs WHERE user_id = ? AND DATE(created_at) = ?", uid, date); err == nil {
			total = intOfAny(row, "c")
		}
		pages := (total + per - 1) / per
		if pages < 1 {
			pages = 1
		}
		if page > pages {
			page = pages
		}
		offset := (page - 1) * per
		rows, _ := s.App.DB.Query(
			`SELECT type, amount, balance_after, grant_part, model, prompt_tokens,
			        completion_tokens, cached_tokens, remark, created_at
			 FROM balance_logs WHERE user_id = ? AND DATE(created_at) = ?
			 ORDER BY id DESC LIMIT ? OFFSET ?`, uid, date, per, offset)
		logs := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			logs = append(logs, map[string]any{
				// moneyOf 而非 floatOfAny：decimal 列以字符串返回，floatOfAny
				// 遇 '-' 直接跳过符号，会把扣费 -1.234567 显示成 +1.234567
				"type":              strOf(row, "type"),
				"amount":            moneyOf(row["amount"]),
				"balance_after":     moneyOf(row["balance_after"]),
				"grant_part":        moneyOf(row["grant_part"]),
				"model":             strOf(row, "model"),
				"prompt_tokens":     appInt(row, "prompt_tokens"),
				"completion_tokens": appInt(row, "completion_tokens"),
				"cached_tokens":     appInt(row, "cached_tokens"),
				"remark":            strOf(row, "remark"),
				"created_at":        strOf(row, "created_at"),
			})
		}
		apiOK(w, map[string]any{"date": date, "logs": logs, "page": page, "pages": pages})
	}
}

// ---------------------------------------------------------------- 工具

// okBody 成功响应体
//
// 用结构体而非 map：Go 对 map 按键名字母序输出（data,ok），
// 而 PHP api_ok 的顺序是 ok,data。结构体按声明顺序序列化，与 PHP 一致。
type okBody struct {
	OK   bool `json:"ok"`
	Data any  `json:"data"`
}

// errBody 错误响应体（用户端形状，PHP api_err 输出 ok,error）
type errBody struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
	// Debug 仅调试开启时出现，与 PHP api_err 保持兼容（PHP 不输出该字段）
	Debug map[string]any `json:"debug,omitempty"`
}

// apiOK 成功响应
func apiOK(w http.ResponseWriter, data any) {
	writeJSON(w, http.StatusOK, okBody{OK: true, Data: data})
}

// apiErr 错误响应
//
// 注意：PHP 侧把 404 统一降级为 400 —— 因为 nginx 的 error_page 404 会把响应体
// 换成 HTML 错误页，前端拿不到 JSON 文案。Go 侧不再有这个问题，
// 但为保持前端行为一致（它按 code 判断），仍沿用 400。
//
// 调试开关打开时额外带 debug 字段（调用点 + 堆栈），生产默认不带。
//
// 身份收口：只有「来自管理端」的响应才附调试详情。普通用户触发 5xx
// 只看到友好文案——否则任何登录用户都能拿到内部函数名与行号。
func apiErr(w http.ResponseWriter, msg string, code int) {
	if code == 404 {
		code = 400
	}
	// 5xx 才附调试信息：4xx 是客户端问题，堆栈对排查没有价值还泄露内部结构
	var dbg map[string]any
	if code >= 500 {
		// debugAdminOnly 为关时（单机自排查）保持旧行为；为开时仅管理端可见
		if !DebugAdminOnly() || isAdminWriter(w) {
			dbg = errDebug(msg)
		}
	}
	writeJSON(w, code, errBody{OK: false, Error: msg, Debug: dbg})
}

func appInt(m map[string]any, k string) int {
	return intOfAny(m, k)
}

func sessionID(r *http.Request, kind string) string {
	name := userCookieName
	if kind == "admin" {
		name = adminCookieName
	}
	if c, err := r.Cookie(name); err == nil {
		return c.Value
	}
	return ""
}

func nullableInt(m map[string]any, k string) *int {
	v, ok := m[k]
	if !ok || v == nil {
		return nil
	}
	n := intOfAny(m, k)
	return &n
}

func defaultStr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// ---------------------------------------------------------------- 限速

func (s *Server) throttleKey(action, ip string) string {
	// 15 分钟窗口
	window := time.Now().Truncate(15 * time.Minute).Format("2006010215")
	return "thr:" + action + ":" + ip + ":" + window
}

func (s *Server) throttleLocked(action, ip string) bool {
	row, err := s.App.DB.QueryRow(
		"SELECT count FROM rate_counters WHERE ckey = ? AND period = ?", s.throttleKey(action, ip), "win")
	if err != nil {
		return false
	}
	return intOfAny(row, "count") >= 5
}

func (s *Server) throttleFail(action, ip string) {
	s.App.ThrottleFail(s.throttleKey(action, ip))
}

func (s *Server) throttleClear(action, ip string) {
	s.App.DB.Exec("DELETE FROM rate_counters WHERE ckey = ?", s.throttleKey(action, ip))
}

func clientIP(r *http.Request) string {
	if v := r.Header.Get("CF-Connecting-IP"); v != "" {
		return strings.TrimSpace(v)
	}
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		if i := strings.Index(v, ","); i > 0 {
			return strings.TrimSpace(v[:i])
		}
		return strings.TrimSpace(v)
	}
	if i := strings.LastIndex(r.RemoteAddr, ":"); i > 0 {
		return r.RemoteAddr[:i]
	}
	return r.RemoteAddr
}

var _ = json.Marshal

// userSourceProbe 用户自有源的探活（测试连接 / 查余额 / 获取模型 / 测速）
//
// 与 PHP api/user-routes/source-test.php 一致：必须校验源归属，
// 只能探测 user_id = 自己 的源（防 IDOR）。
func (s *Server) userSourceProbe(w http.ResponseWriter, r *http.Request, route string, sess *session, user map[string]any) {
	uid := appInt(user, "id")
	body, _ := decodeJSONBody(r)
	sid := appInt(body, "id")
	if sid <= 0 {
		apiErr(w, "ID 无效", 400)
		return
	}
	// 归属校验
	src, err := s.App.DB.QueryRow(
		"SELECT * FROM api_sources WHERE id = ? AND user_id = ?", sid, uid)
	if err != nil || src == nil {
		apiErr(w, "API源不存在或无权操作", 400)
		return
	}
	// 必须有启用中的密钥才能探测
	if keys := s.App.SourceKeysEnabled(sid); len(keys) == 0 {
		apiErr(w, "该源没有启用的密钥", 400)
		return
	}

	switch route {
	case "source_test":
		res := s.App.ProbeSource(src)
		if !res.OK {
			apiErr(w, res.Message, 400)
			return
		}
		apiOK(w, map[string]any{
			"status": "ok", "message": res.Message, "model": res.Model, "ms": res.MS,
		})

	case "balance":
		res := s.App.ProbeBalance(src)
		if !res.OK {
			apiErr(w, res.Message, 400)
			return
		}
		apiOK(w, map[string]any{"status": "ok", "message": res.Message, "balance": res.Balance})

	case "source_fetch_models":
		// 与后台同一条分派：反代源走各自目录接口，普通源走标准 /models
		res := s.App.ProbeModels(src)
		if !res.OK {
			apiErr(w, res.Message, 400)
			return
		}
		apiOK(w, map[string]any{"models": res.Models, "caps": res.Caps, "url": res.URL})

	case "source_speed_test":
		models := toStringList(src["models"])
		if len(models) == 0 {
			apiErr(w, "该源未配置模型，无法测速", 400)
			return
		}
		results := make([]map[string]any, 0, len(models))
		for _, m := range models {
			if m == "*" {
				continue
			}
			// 每个模型测 2 次取最快（与 PHP 一致）
			best := 0
			errMsg := ""
			for i := 0; i < 2; i++ {
				res := s.App.ProbeSpeed(src, m)
				if res.OK {
					if best == 0 || res.MS < best {
						best = res.MS
					}
				} else if errMsg == "" {
					errMsg = res.Message
				}
			}
			item := map[string]any{"model": m}
			if best > 0 {
				item["ms"] = best
				// 写入 model_meta.speed_ms（供选源排序用）
				s.App.DB.Exec(
					`INSERT INTO model_meta (source_id, model_id, speed_ms, speed_at)
					 VALUES (?,?,?,NOW())
					 ON DUPLICATE KEY UPDATE speed_ms=VALUES(speed_ms), speed_at=VALUES(speed_at)`,
					sid, m, best)
			} else {
				item["error"] = errMsg
			}
			results = append(results, item)
		}
		s.App.CacheClear("sources")
		apiOK(w, map[string]any{"results": results})
	}
}

// validCompatMode 字段兼容策略的合法取值
//
// 三档语义见 internal/app/field_compat.go。旧三态（strict/convert/drop）
// 仍接受，写入时会由 app.normalizeCompatPolicy 就近映射到新三档，
// 避免老配置在升级后变成非法值。
func validCompatMode(m string) bool {
	switch m {
	case "passthrough", "convert_only", "ensure":
		return true
	case "strict", "convert", "drop":
		return true // 旧别名，兼容历史配置
	}
	return false
}

// compatOfRow 把 client_keys.compat_json 解析成前端可用的结构
//
// 空值返回 convert_only：与后端默认行为一致（仅做转换，转不了原样发送），
// 前端不需要为「未配置」特判。
func compatOfRow(row map[string]any) map[string]any {
	out := map[string]any{"mode": "convert_only", "fields": map[string]string{}}
	raw := strings.TrimSpace(strOf(row, "compat_json"))
	if raw == "" {
		return out
	}
	var doc map[string]any
	if json.Unmarshal([]byte(raw), &doc) != nil || doc == nil {
		return out
	}
	if m, ok := doc["mode"].(string); ok && validCompatMode(strings.ToLower(m)) {
		out["mode"] = strings.ToLower(m)
	}
	fields := map[string]string{}
	if fm, ok := doc["fields"].(map[string]any); ok {
		for k, v := range fm {
			if sv, ok := v.(string); ok && validCompatMode(strings.ToLower(sv)) {
				fields[strings.ToLower(k)] = strings.ToLower(sv)
			}
		}
	}
	out["fields"] = fields
	return out
}
