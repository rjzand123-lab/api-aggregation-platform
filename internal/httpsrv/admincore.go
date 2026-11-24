// 管理端业务实现：仪表盘、用户、密钥、日志、财务、费率、卡密、设置。
//
// 对齐 PHP api/admin-routes/*。所有输出字段名与类型与 PHP 保持一致，
// 因为前端 JS 直接读这些字段（改名会导致后台页面静默失效）。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"aiapigo/internal/app"
)

// boolInt 布尔转 0/1（PHP 侧的开关字段一律以整数下发，前端用 +g.xxx 强转）
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---------------------------------------------------------------- 仪表盘

// adminDashboard 仪表盘统计
func (s *Server) adminDashboard(w http.ResponseWriter, r *http.Request) {
	// q1 执行单值查询。
	// 注意：不能按列名取值——无别名的聚合列（如 COALESCE(...)）列名不可预期，
	// 必须取结果行里的第一个值。这就是 today_tokens/avg_ms 曾返回 0 的原因。
	q1 := func(sql string) int {
		rows, err := s.App.DB.Query(sql)
		if err != nil || len(rows) == 0 {
			return 0
		}
		for _, v := range rows[0] {
			return intOfAny(map[string]any{"v": v}, "v")
		}
		return 0
	}

	// 今日日期（站点时区）：汇总表按日存，用参数绑定而不是 CURDATE()，
	// 保证「今日」口径与 a.Now() 的站点时区一致（CURDATE() 取的是 MySQL 会话时区）
	today := s.App.Now().Format("2006-01-02")
	todayParts := s.dashTodayParts(today)
	todayOK, todayFail, todayTok, avgMS := todayParts.OK, todayParts.Fail, todayParts.Total, todayParts.AvgMS

	stats := map[string]any{
		"sources":    q1("SELECT COUNT(*) FROM api_sources"),
		"sources_on": q1("SELECT COUNT(*) FROM api_sources WHERE status = 1"),
		"keys":       q1("SELECT COUNT(*) FROM client_keys"),
		"users":      q1("SELECT COUNT(*) FROM users"),
		// 今日与累计全部读日汇总表：清空明细（logs_purge）不再让这些数字归零。
		// 累计成功数因此成为「只增不减」的运营指标，符合直觉。
		"today_ok":   todayOK,
		"today_fail": todayFail,
		"total_ok":   s.dashTotalOK(),
		// 载荷降级告警：载荷记录关闭时不提示（没在记录，降级无意义）
		"payload_alert": nil,
	}

	// 总 token（独立累计表 usage_totals：清空日志不影响累计、BIGINT 无上限）
	stats["tokens"] = map[string]any{"total": q1("SELECT CAST(total_tokens AS SIGNED) FROM usage_totals WHERE id = 1")}

	stats["today_tokens"] = todayTok
	// 今日 token 分项（2026-11-24）：供概览卡片展示「总 token / 命中 / 未命中 / 输出」。
	// 口径与 trend 一致，三路互不重叠：hit + uncached = 输入，out 独立。
	stats["today_token_parts"] = map[string]any{
		"total":    todayParts.Total,
		"hit":      todayParts.Hit,
		"uncached": todayParts.Uncached,
		"out":      todayParts.Out,
		"input":    todayParts.Hit + todayParts.Uncached,
	}
	stats["avg_ms"] = avgMS

	// 近 7 天趋势（前端按日期补齐空白天）
	stats["trend"] = s.dashTrend(7)

	// 趋势图悬停明细：按天「用户 × 模型 → token」（2026-11-24 需第5条）
	stats["trend_user_model"] = s.dashTrendUserModel(7, 40)

	// 全站累积 token（2026-11-24 第3条：总 Token 卡片要区分「今日」与「全站累积」）
	//
	// 优先级：usage_totals 是独立累计表（BIGINT 无上限、清空日志不受影响），
	// 是权威来源；若该表还没被初始化（值为 0 或表不存在），退回
	// SUM(usage_daily) 兜底，避免卡片显示一个恒定的 0。
	allTok := q1("SELECT CAST(total_tokens AS SIGNED) FROM usage_totals WHERE id = 1")
	if allTok <= 0 {
		allTok = q1("SELECT COALESCE(SUM(prompt_tokens + completion_tokens),0) FROM usage_daily")
	}
	stats["tokens_all"] = allTok

	// 今日模型 Top 6
	stats["top_models"] = s.dashTopModels(today, 6)

	// 今日各源成功/失败
	stats["sources_today"] = s.dashSourcesToday(today, 20)

	// 今日各用户用量（需求：分散显示每个用户今天用了多少、成功失败多少）
	stats["users_today"] = s.dashUsersToday(today, 20)

	apiOK(w, stats)
}

// queryUserID 从 query 里取用户 id，兼容 uid / user_id 两种写法。
//
// 前端各页历史命名不统一（有的传 uid，有的传 user_id），
// 后端只认一种时筛选会被静默忽略——不报错、只是结果不对，
// 属于最难发现的一类 bug。这里统一收口。
func queryUserID(r *http.Request) int {
	for _, k := range []string{"uid", "user_id"} {
		if v := app.AtoiSafe(strings.TrimSpace(r.URL.Query().Get(k))); v > 0 {
			return v
		}
	}
	return 0
}

// payloadSource 载荷来源标记，供前端决定展示方式
//
// 前端 admin-logs-render.js 依赖 d.source：'none' 时提示「该记录没有载荷」。
// 早期后端根本没回这个字段，前端拿到 undefined 既不算 none 也不算有内容，
// 弹窗打开是空的——用户以为功能坏了。
func payloadSource(reqBody, upErr, path string) string {
	if reqBody == "" && upErr == "" && path == "" {
		return "none"
	}
	if path != "" {
		return "file"
	}
	return "db"
}

// countByUser 按 user_id 聚合计数（用户列表一次查完，避免 N+1）
//
// table 只接受代码内常量（调用方写死 client_keys / api_sources），
// 不来自用户输入，因此拼进 SQL 没有注入面。
func (s *Server) countByUser(table string) map[int]int {
	out := map[int]int{}
	if table != "client_keys" && table != "api_sources" {
		return out
	}
	rows, err := s.App.DB.Query(
		"SELECT user_id, COUNT(*) c FROM " + table +
			" WHERE user_id IS NOT NULL GROUP BY user_id")
	if err != nil {
		return out
	}
	for _, r := range rows {
		out[intOfAny(r, "user_id")] = intOfAny(r, "c")
	}
	return out
}

// ---------------------------------------------------------------- 用户管理

// adminUsers 用户管理
func (s *Server) adminUsers(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "users":
		rows, err := s.App.DB.Query(
			`SELECT id, username, level, enabled, balance, granted_balance, granted_expire_at, created_at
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
				"id":              uid,
				"username":        strOf(row, "username"),
				"level":           appInt(row, "level"),
				"level_name":      app.LevelName(appInt(row, "level")),
				"enabled":         appInt(row, "enabled"),
				"balance":         floatOfAny(row["balance"]),
				"granted_balance": floatOfAny(row["granted_balance"]),
				// 赠送余额过期时间：用户页合并财务后，这一列直接显示在列表里
				// （原来是财务页独有的字段，合并后两个页面共用同一份 users 数据）
				"granted_expire_at": nullableStrValue(row, "granted_expire_at"),
				// 字段名必须与前端 admin-users.js 读取的完全一致（key_n / source_n）。
				// 早期后端只回 keys，前端读 key_n 恒为 undefined，列表里
				// 「密钥数」「接入源」两列永远显示空——管理员以为用户没数据。
				"key_n":      keyCount,
				"source_n":   srcCount,
				"keys":       keyCount, // 保留旧键名，外部脚本可能还在读
				// 额外额度标识：无额度时给空字符串，前端据此决定是否渲染徽标。
				// 字段名与 admin-users-render.js 读取键逐字一致。
				"grant_status":      grantMap[uid]["status"],
				"grant_status_name": grantMap[uid]["status_name"],
				"grant_tier_names":  grantMap[uid]["tier_names"],
				"grant_remain":      grantMap[uid]["token_remain"],
				"created_at":        strOf(row, "created_at"),
			})
		}
		apiOK(w, map[string]any{"users": list})

	case "user_create":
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
		level := appInt(body, "level")
		_, lastID, err := s.App.DB.Exec(
			"INSERT INTO users (username, pass_hash, level, enabled) VALUES (?,?,?,1)",
			username, hash, level)
		if err != nil {
			apiErr(w, "创建失败", 500)
			return
		}
		apiOK(w, map[string]any{"id": lastID})

	case "user_set_level":
		body, _ := decodeJSONBody(r)
		uid := appInt(body, "id")
		level := appInt(body, "level")
		if uid <= 0 {
			apiErr(w, "参数错误", 400)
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
		apiOK(w, map[string]any{"level": level})

	case "user_batch":
		// 用户批量操作（封禁 / 启用 / 删除）
		//
		// 需求第 4 条：用户列表要能勾选后批量处理。单个 user_toggle 只能一次一个，
		// 管理员清理一批违规账号要点几十次。
		//
		// 安全边界：
		//   - ids 必须是正整数数组，逐个校验后参数化（不拼字符串）
		//   - 最多 200 个/次，避免一次误操作删掉整库
		//   - 删除是**物理删除**且级联清理该用户的密钥与源（否则留下孤儿行，
		//     且残留的密钥仍然能通过鉴权——那才是最危险的）
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		action := strings.TrimSpace(strOf(body, "action"))
		if action != "ban" && action != "enable" && action != "delete" {
			apiErr(w, "action 必须是 ban / enable / delete", 400)
			return
		}
		ids := toIntList(body["ids"])
		if len(ids) == 0 {
			apiErr(w, "请至少选择一个用户", 400)
			return
		}
		if len(ids) > 200 {
			apiErr(w, "一次最多操作 200 个用户", 400)
			return
		}
		done := 0
		for _, uid := range ids {
			if uid <= 0 {
				continue
			}
			switch action {
			case "ban", "enable":
				enabled := 0
				if action == "enable" {
					enabled = 1
				}
				if affected, _, e := s.App.DB.Exec(
					"UPDATE users SET enabled = ? WHERE id = ?", enabled, uid); e == nil && affected > 0 {
					done++
				}
			case "delete":
				// 级联：先删该用户的密钥与源（含源的密钥），再删用户。
				// 顺序不能反：删了用户就查不到他有哪些源了。
				if rows, e := s.App.DB.Query("SELECT id FROM api_sources WHERE user_id = ?", uid); e == nil {
					for _, row := range rows {
						sid := intOfAny(row, "id")
						s.App.DB.Exec("DELETE FROM source_keys WHERE source_id = ?", sid)
					}
				}
				s.App.DB.Exec("DELETE FROM api_sources WHERE user_id = ?", uid)
				s.App.DB.Exec("DELETE FROM client_keys WHERE user_id = ?", uid)
				if affected, _, e := s.App.DB.Exec("DELETE FROM users WHERE id = ?", uid); e == nil && affected > 0 {
					done++
				}
			}
		}
		// 用户禁用/删除后其密钥必须即时失效（缓存里还有旧 enabled 状态）
		s.App.CacheClear("keys")
		s.App.CacheClear("sources")
		apiOK(w, map[string]any{"affected": done, "requested": len(ids), "action": action})

	case "user_toggle":
		body, _ := decodeJSONBody(r)
		uid := appInt(body, "id")
		enabled := boolToIntVal(body["enabled"])
		// 注意：users 表的列是 enabled，不是 status（历史 bug 曾误用 status 导致 500）
		affected, _, err := s.App.DB.Exec("UPDATE users SET enabled = ? WHERE id = ?", enabled, uid)
		if err != nil {
			apiErr(w, "更新失败", 500)
			return
		}
		if affected == 0 {
			apiErr(w, "用户不存在", 400)
			return
		}
		// 用户禁用后其密钥应即时失效
		s.App.CacheClear("keys")
		apiOK(w, map[string]any{})

	case "user_reset_pass":
		body, _ := decodeJSONBody(r)
		uid := appInt(body, "id")
		password := strOf(body, "password")
		if msg := app.RegisterValidatePassword(password); msg != "" {
			apiErr(w, msg, 400)
			return
		}
		hash, herr := HashPassword(password)
		if herr != nil {
			apiErr(w, "密码哈希失败", 500)
			return
		}
		affected, _, err := s.App.DB.Exec("UPDATE users SET pass_hash = ? WHERE id = ?", hash, uid)
		if err != nil || affected == 0 {
			apiErr(w, "用户不存在", 400)
			return
		}
		apiOK(w, map[string]any{})

	case "user_sources":
		// 管理端查看某用户的自有源。
		//
		// 参数名兼容两种写法：前端 admin-users.js 传的是 user_id，
		// 早期这里只读 id —— 结果前端永远拿到「参数错误」400，
		// 「查看API源 / 接入源」按钮点下去只弹一个红条。
		uid := 0
		for _, k := range []string{"user_id", "id"} {
			if v := strings.TrimSpace(r.URL.Query().Get(k)); v != "" {
				if n := app.AtoiSafe(v); n > 0 {
					uid = n
					break
				}
			}
		}
		if uid <= 0 {
			apiErr(w, "参数错误", 400)
			return
		}
		rows, _ := s.App.DB.Query(
			`SELECT id, name, base_url, protocol, tier, status, priority, models, vision_models
			 FROM api_sources WHERE user_id = ? ORDER BY id DESC`, uid)
		list := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			// 上游密钥只回备注名与启停状态，绝不下发 key_value 明文
			keyRows, _ := s.App.DB.Query(
				"SELECT note, enabled FROM source_keys WHERE source_id = ? ORDER BY id ASC",
				appInt(row, "id"))
			keys := make([]map[string]any, 0, len(keyRows))
			for _, kr := range keyRows {
				keys = append(keys, map[string]any{
					"note":    strOf(kr, "note"),
					"enabled": appInt(kr, "enabled"),
				})
			}
			list = append(list, map[string]any{
				"id":            appInt(row, "id"),
				"name":          strOf(row, "name"),
				"base_url":      strOf(row, "base_url"),
				"protocol":      strOf(row, "protocol"),
				"tier":          appInt(row, "tier"),
				"models":        strOf(row, "models"),
				"vision_models": strOf(row, "vision_models"),
				"keys":          keys,
				"status":        appInt(row, "status"),
				"priority":      appInt(row, "priority"),
			})
		}
		apiOK(w, map[string]any{"sources": list})
	}
}

// ---------------------------------------------------------------- 密钥管理

// adminKeys 密钥管理
func (s *Server) adminKeys(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "keys":
		rows, err := s.App.DB.Query(
			`SELECT k.id, k.user_id, k.name, k.key_type, k.key_tiers, k.enabled, k.ds_opt,
			        k.rep_detect, k.daily_limit, k.quota_limit, k.quota_used,
			        k.request_count, k.prefer, k.compat_json, k.created_at, u.username owner_name
			 FROM client_keys k LEFT JOIN users u ON u.id = k.user_id
			 ORDER BY k.id DESC`)
		if err != nil {
			apiErr(w, "查询失败", 500)
			return
		}
		list := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			list = append(list, map[string]any{
				"id":            appInt(row, "id"),
				"user_id":       nullableIntValue(row, "user_id"),
				"owner_name":    strOf(row, "owner_name"),
				"name":          strOf(row, "name"),
				"key_type":      nullableIntValue(row, "key_type"),
				"key_tiers":     appInt(row, "key_tiers"),
				"enabled":       appInt(row, "enabled"),
				"ds_opt":        appInt(row, "ds_opt"),
				"rep_detect":    appInt(row, "rep_detect"),
				"daily_limit":   appInt(row, "daily_limit"),
				"quota_limit":   floatOfAny(row["quota_limit"]),
				"quota_used":    floatOfAny(row["quota_used"]),
				"request_count": appInt(row, "request_count"),
				"prefer":        strOf(row, "prefer"),
				"compat":        compatOfRow(row),
				"created_at":    strOf(row, "created_at"),
			})
		}
		apiOK(w, map[string]any{"keys": list})

	case "key_create":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		plain := "sk-" + randomHex(48)
		keyHash := app.HashKey(plain)
		name := defaultStr(strings.TrimSpace(strOf(body, "name")), "未命名密钥")
		mask := appInt(body, "key_tiers")
		if mask == 0 {
			mask = 15
		}
		keyType := app.KeyTypeFromMask(mask)
		if v, ok := body["key_type"]; ok && v != nil {
			keyType = appInt(body, "key_type")
		}
		var userID any
		if uid := appInt(body, "user_id"); uid > 0 {
			userID = uid
		}
		_, _, err = s.App.DB.Exec(
			`INSERT INTO client_keys (user_id, name, key_value, key_type, key_tiers, enabled,
			        ds_opt, rep_detect, daily_limit, prefer)
			 VALUES (?,?,?,?,?,1,?,?,?,?)`,
			userID, name, keyHash, keyType, mask,
			appInt(body, "ds_opt"), appInt(body, "rep_detect"),
			appInt(body, "daily_limit"), defaultStr(strOf(body, "prefer"), "chat"))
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
		var col string
		var val any
		switch route {
		case "key_toggle":
			col, val = "enabled", boolToIntVal(body["enabled"])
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
		// 必须检查影响行数：对不存在的 id 返回 200 会让前端以为操作成功，
		// 实际什么都没改（静默失败）。key_delete / key_type_update 早已这样校验。
		affected, _, err := s.App.DB.Exec("UPDATE client_keys SET "+col+" = ? WHERE id = ?", val, keyID)
		if err != nil {
			apiErr(w, "更新失败", 500)
			return
		}
		if affected == 0 {
			apiErr(w, "密钥不存在", 400)
			return
		}
		s.App.CacheClear("keys")
		apiOK(w, map[string]any{})

	case "key_delete":
		body, _ := decodeJSONBody(r)
		keyID := appInt(body, "id")
		affected, _, err := s.App.DB.Exec("DELETE FROM client_keys WHERE id = ?", keyID)
		if err != nil || affected == 0 {
			apiErr(w, "密钥不存在", 400)
			return
		}
		s.App.CacheClear("keys")
		apiOK(w, map[string]any{})

	case "key_type_update":
		body, _ := decodeJSONBody(r)
		keyID := appInt(body, "id")
		row, err := s.App.DB.QueryRow("SELECT id, key_type, key_tiers FROM client_keys WHERE id = ?", keyID)
		if err != nil || row == nil {
			apiErr(w, "密钥不存在", 400)
			return
		}
		newMask := appInt(body, "key_tiers")
		keyType := app.KeyTypeFromMask(newMask)
		// 前端可能直接传 key_type（如反代 6），要尊重
		if v, ok := body["key_type"]; ok && v != nil {
			keyType = appInt(body, "key_type")
		} else if nullableIntValue(row, "key_type") != nil && *nullableIntValue(row, "key_type") == app.KEYTypeRelay {
			// 原为反代密钥时必须保持 6，否则会被降级
			keyType = app.KEYTypeRelay
		}
		s.App.DB.Exec("UPDATE client_keys SET key_tiers = ?, key_type = ? WHERE id = ?", newMask, keyType, keyID)
		s.App.CacheClear("keys")
		apiOK(w, map[string]any{"key_tiers": newMask, "key_type": keyType})

	case "key_batch":
		body, _ := decodeJSONBody(r)
		action := strOf(body, "action")
		ids := toIntList(body["ids"])
		if len(ids) == 0 {
			apiErr(w, "请选择密钥", 400)
			return
		}
		// 数组全参数化 IN 占位符，杜绝注入
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
		args := make([]any, 0, len(ids))
		for _, id := range ids {
			args = append(args, id)
		}
		var affected int64
		var err error
		switch action {
		case "delete":
			affected, _, err = s.App.DB.Exec("DELETE FROM client_keys WHERE id IN ("+placeholders+")", args...)
		case "disable":
			affected, _, err = s.App.DB.Exec("UPDATE client_keys SET enabled = 0 WHERE id IN ("+placeholders+")", args...)
		case "enable":
			affected, _, err = s.App.DB.Exec("UPDATE client_keys SET enabled = 1 WHERE id IN ("+placeholders+")", args...)
		default:
			apiErr(w, "action 必须是 delete/disable/enable", 400)
			return
		}
		if err != nil {
			apiErr(w, "批量操作失败", 500)
			return
		}
		s.App.CacheClear("keys")
		apiOK(w, map[string]any{"affected": affected})
	}
}

// ---------------------------------------------------------------- 日志

// adminLogs 请求日志
func (s *Server) adminLogs(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "logs":
		// 参数与 PHP api/admin-routes/logs.php 对齐：per=30，支持 status/source/key/q/group
		page := maxI(1, app.AtoiSafe(r.URL.Query().Get("page")))
		const per = 30

		where := []string{"1=1"}
		args := []any{}
		// q：模型名模糊（PHP 用 ESCAPE '!' 处理 % _ 通配符）
		if v := strings.TrimSpace(r.URL.Query().Get("q")); v != "" {
			esc := strings.ReplaceAll(v, "!", "!!")
			esc = strings.ReplaceAll(esc, "%", "!%")
			esc = strings.ReplaceAll(esc, "_", "!_")
			where = append(where, "r.model LIKE ? ESCAPE '!'")
			args = append(args, "%"+esc+"%")
		}
		if v := strings.TrimSpace(r.URL.Query().Get("status")); v == "0" || v == "1" {
			where = append(where, "r.status = ?")
			args = append(args, app.AtoiSafe(v))
		}
		if v := app.AtoiSafe(r.URL.Query().Get("source")); v > 0 {
			where = append(where, "r.source_id = ?")
			args = append(args, v)
		}
		if v := app.AtoiSafe(r.URL.Query().Get("key")); v > 0 {
			where = append(where, "r.client_key_id = ?")
			args = append(args, v)
		}
		whereSQL := strings.Join(where, " AND ")

		// 时间分组：none=不分组（每行一组）；10m/1h/1d=按窗口聚合
		fGroup := strings.TrimSpace(r.URL.Query().Get("group"))
		if fGroup != "10m" && fGroup != "1h" && fGroup != "1d" {
			fGroup = "none"
		}
		winSize := map[string]int64{"10m": 600, "1h": 3600, "1d": 86400}[fGroup]

		total := 0
		if row, err := s.App.DB.QueryRow("SELECT COUNT(*) c FROM request_logs r WHERE "+whereSQL, args...); err == nil {
			total = intOfAny(row, "c")
		}

		// 取当前页明细（PHP 同样是先算 total 再切页）
		//
		// 诊断列（质量保障）必须一并查出来：前端 admin-logs-diag.js 的「诊断」
		// 列读的就是 upstream_model / trim_applied / attempt_count /
		// response_state / protocol_findings 等。早期 SELECT 里漏了这些列，
		// 结果诊断列永远只显示「—」——PHP 版本能看到的诊断信息在 Go 版本里全丢了。
		listArgs := append(append([]any{}, args...), per, (page-1)*per)
		rows, err := s.App.DB.Query(
			`SELECT r.id, r.client_key_id, r.source_id, r.source_key_note, r.model, r.stream,
			        r.status, r.status_code, r.response_ms, r.ttft_ms, r.prompt_tokens,
			        r.completion_tokens, r.cached_tokens, r.cost, r.finish_reason,
			        r.protocol_in, r.protocol_out, r.error_message, r.requested_at, r.created_at,
			        c.name AS client_name, s.name AS source_name,
			        r.upstream_model, r.messages_count, r.prompt_chars_sent,
			        r.trim_applied, r.trimmed_messages_count, r.tools_count, r.tool_calls_count,
			        r.attempt_count, r.response_state, r.protocol_findings,
			        r.model_identity_changed, r.identity_change_reason, r.parameter_profile,
			        r.payload_path, r.recv_at, r.sent_at, r.resp_at,
			        (r.request_body IS NOT NULL AND r.request_body <> '') AS has_inline_body
			 FROM request_logs r
			 LEFT JOIN client_keys c ON c.id = r.client_key_id
			 LEFT JOIN api_sources s ON s.id = r.source_id
			 WHERE `+whereSQL+`
			 ORDER BY r.id DESC LIMIT ? OFFSET ?`, listArgs...)
		if err != nil {
			apiErr(w, "查询失败", 500)
			return
		}
		list := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			list = append(list, map[string]any{
				"id":                appInt(row, "id"),
				"client_key_id":     nullableIntValue(row, "client_key_id"),
				"client_name":       strOf(row, "client_name"),
				"source_id":         nullableIntValue(row, "source_id"),
				"source_name":       strOf(row, "source_name"),
				"source_key_note":   strOf(row, "source_key_note"),
				"model":             strOf(row, "model"),
				"stream":            appInt(row, "stream"),
				"status":            appInt(row, "status"),
				"status_code":       appInt(row, "status_code"),
				"response_ms":       appInt(row, "response_ms"),
				"ttft_ms":           appInt(row, "ttft_ms"),
				"prompt_tokens":     appInt(row, "prompt_tokens"),
				"completion_tokens": appInt(row, "completion_tokens"),
				"cached_tokens":     appInt(row, "cached_tokens"),
				"cost":              floatOfAny(row["cost"]),
				"finish_reason":     strOf(row, "finish_reason"),
				"protocol_in":       strOf(row, "protocol_in"),
				"error_message":     strOf(row, "error_message"),
				// has_payload 决定列表里是否出现「查看请求」按钮。
				//
				// 两个来源都要认（2026-11-23 修复）：载荷正常落盘时正文在文件里、
				// 库里只有 payload_path；但**落盘降级**时正文会回写 request_body 列
				// （超 2MB 还拆到 request_payload_parts）。旧实现只看 payload_path，
				// 于是降级期间（磁盘满/权限问题）所有请求的按钮集体消失，
				// 明明库里有正文却打不开——这也是「有的能看有的不能看」的成因之一。
				"has_payload": boolToIntVal(strOf(row, "payload_path") != "" ||
					intOfAny(row, "has_inline_body") == 1),
				"requested_at": strOf(row, "requested_at"),
				"created_at":   strOf(row, "created_at"),
				// ---- 质量保障诊断列（前端「诊断」列 + 明细弹窗依赖）----
				"upstream_model":         strOf(row, "upstream_model"),
				"messages_count":         appInt(row, "messages_count"),
				"prompt_chars_sent":      appInt(row, "prompt_chars_sent"),
				"trim_applied":           appInt(row, "trim_applied"),
				"trimmed_messages_count": appInt(row, "trimmed_messages_count"),
				"tools_count":            appInt(row, "tools_count"),
				"tool_calls_count":       appInt(row, "tool_calls_count"),
				"attempt_count":          appInt(row, "attempt_count"),
				"response_state":         strOf(row, "response_state"),
				"protocol_findings":      strOf(row, "protocol_findings"),
				"protocol_out":           strOf(row, "protocol_out"),
				"model_identity_changed": appInt(row, "model_identity_changed"),
				"identity_change_reason": strOf(row, "identity_change_reason"),
				"parameter_profile":      strOf(row, "parameter_profile"),
				"payload_path":           strOf(row, "payload_path"),
				// 三段绝对时间点：前端首列 title 用它区分「网络 / 上游 / 自身处理」耗时
				"recv_at": strOf(row, "recv_at"),
				"sent_at": strOf(row, "sent_at"),
				"resp_at": strOf(row, "resp_at"),
			})
		}

		// 组装 groups：前端 admin-logs.js 读 d.groups（每组含 items）
		groups := []map[string]any{}
		if winSize > 0 && len(list) > 0 {
			// 按「日期 + 窗口序号」聚合
			order := []string{}
			byKey := map[string]*map[string]any{}
			for _, it := range list {
				ts := parseLogTime(strOf(it, "created_at"))
				day := time.Unix(ts, 0).Format("2006-01-02")
				dayStart := parseLogTime(day + " 00:00:00")
				win := (ts - dayStart) / winSize
				key := day + "|" + itoa(int(win))
				if g, ok := byKey[key]; ok {
					items := (*g)["items"].([]map[string]any)
					(*g)["items"] = append(items, it)
				} else {
					startSec := dayStart + win*winSize
					endSec := dayStart + (win+1)*winSize - 1
					if endSec > dayStart+86400-1 {
						endSec = dayStart + 86400 - 1
					}
					g := map[string]any{
						"window": ts,
						"start":  time.Unix(startSec, 0).Format("2006-01-02 15:04"),
						"end":    time.Unix(endSec, 0).Format("2006-01-02 15:04"),
						"items":  []map[string]any{it},
					}
					byKey[key] = &g
					order = append(order, key)
				}
			}
			for _, k := range order {
				groups = append(groups, *byKey[k])
			}
		} else {
			for _, it := range list {
				groups = append(groups, map[string]any{
					"client_key_id": it["client_key_id"],
					"model":         it["model"],
					"window":        0,
					"start":         it["created_at"],
					"end":           it["created_at"],
					"items":         []map[string]any{it},
				})
			}
		}

		pages := (total + per - 1) / per
		if pages < 1 {
			pages = 1
		}

		// 下拉筛选项：源列表与密钥列表（PHP 同样附带）
		srcOpts := []map[string]any{}
		if sr, err := s.App.DB.Query("SELECT id, name FROM api_sources ORDER BY priority ASC"); err == nil {
			for _, x := range sr {
				srcOpts = append(srcOpts, map[string]any{"id": appInt(x, "id"), "name": strOf(x, "name")})
			}
		}
		keyOpts := []map[string]any{}
		if kr, err := s.App.DB.Query("SELECT id, name FROM client_keys ORDER BY id ASC"); err == nil {
			for _, x := range kr {
				keyOpts = append(keyOpts, map[string]any{"id": appInt(x, "id"), "name": strOf(x, "name")})
			}
		}

		// 字段名与 PHP 完全一致：前端 admin-logs.js 读 groups/group/pages/total/
		// payload_log/payload_alert/sources/keys，缺任何一个日志页都渲染不出来。
		apiOK(w, map[string]any{
			"groups":        groups,
			"group":         fGroup,
			"total":         total,
			"page":          page,
			"pages":         pages,
			"payload_log":   s.App.SettingInt("payload_log", 0),
			"payload_alert": nil,
			"sources":       srcOpts,
			"keys":          keyOpts,
		})

	case "logs_purge":
		body, _ := decodeJSONBody(r)
		// 兼容两种字段名：前端 admin-logs.js 发的是 keep_days，
		// 而后端曾只读 days —— 字段名不匹配时 appInt 返回 0，于是
		// 「保留最近 7 天」被当成「清空全部」执行。这是真实发生过的事故，
		// 因此两个名字都认，且**都不存在**时才按「全部清空」处理。
		keepDays := appInt(body, "keep_days")
		if keepDays <= 0 {
			keepDays = appInt(body, "days")
		}
		// 保留期上限 365 天：防止前端被改成极大值后「看似没清、实则全留」
		if keepDays > 365 {
			keepDays = 365
		}
		if keepDays <= 0 {
			// 清空全部：日志与载荷文件一起清，避免留下孤儿文件白占磁盘。
			// 注意：日汇总表 usage_daily 与累计表 usage_totals **不删**——
			// 那正是「清日志后图表历史仍在」的实现基础。
			affected, _, err := s.App.DB.Exec("DELETE FROM request_logs")
			if err != nil {
				apiErr(w, "清理失败", 500)
				return
			}
			s.App.DB.Exec("DELETE FROM request_payload_parts")
			purged := s.App.PayloadPurgeAll()
			s.App.CacheClear("all")
			apiOK(w, map[string]any{"affected": affected, "payload_files": purged})
			return
		}
		cutoff := s.App.Now().AddDate(0, 0, -keepDays).Format("2006-01-02 15:04:05")
		affected, _, err := s.App.DB.Exec("DELETE FROM request_logs WHERE created_at < ?", cutoff)
		if err != nil {
			apiErr(w, "清理失败", 500)
			return
		}
		// 同步清理该保留期之前的载荷文件（按日期目录整目录删，比逐条删快得多）
		cutoffDay := s.App.Now().AddDate(0, 0, -keepDays).Format("2006-01-02")
		purged := s.App.PayloadPurgeBefore(cutoffDay)
		apiOK(w, map[string]any{"affected": affected, "payload_files": purged})

	case "log_payload":
		// 载荷记录默认关闭：明确告知前端（前端据此隐藏按钮）
		//
		// id 的取法必须兼容两种传参：前端 admin-logs-render.js 用的是
		// GET ?route=log_payload&id=N（query），早期这里只读 JSON body，
		// 于是 logID 恒为 0，点「查看请求载荷」永远拿不到内容。
		logID := 0
		if v := strings.TrimSpace(r.URL.Query().Get("id")); v != "" {
			logID = app.AtoiSafe(v)
		}
		if logID <= 0 {
			if body, err := decodeJSONBody(r); err == nil {
				logID = appInt(body, "id")
			}
		}
		if logID <= 0 {
			apiErr(w, "参数错误：缺少日志 id", 400)
			return
		}
		// 文件优先（完整无截断），读不到回落到库里正文与分段表
		reqBody, upErr, path := s.App.PayloadDetail(int64(logID))
		apiOK(w, map[string]any{
			"request_body":   reqBody,
			"upstream_error": upErr,
			"payload_path":   path,
			"source":         payloadSource(reqBody, upErr, path),
		})
	}
}

// ---------------------------------------------------------------- 财务

// adminBilling 余额调整 / 流水 / 密钥封顶
func (s *Server) adminBilling(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "balance_adjust":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		// 兼容两种字段名：前端弹窗（admin-user-billing.js）传 uid，
		// 其它调用方/旧接口传 user_id。
		//
		// 历史缺陷（2026-11-23 修复）：这里原先只读 user_id，前端却只发 uid，
		// 于是 uid 恒为 0 → 直接落进「参数错误」分支 → 后台「调整余额」
		// 弹窗任何操作都失败，且 balance_logs 里查不到任何 balance_adjust 记录
		// （因为在写库之前就被拒绝了）。表现为「点确认就提示参数错误」。
		uid := appInt(body, "user_id")
		if uid <= 0 {
			uid = appInt(body, "uid")
		}
		if uid <= 0 {
			apiErr(w, "参数错误：缺少用户 ID", 400)
			return
		}

		amount := floatOfAny(body["amount"])
		if amount == 0 {
			apiErr(w, "参数错误：金额不能为 0", 400)
			return
		}
		if amount < 0 {
			amount = -amount // 统一按金额绝对值处理，方向由 action 决定
		}
		remark := strOf(body, "remark")

		// action 决定这笔钱进哪个口袋：
		//   recharge 充值 → 全部计入普通余额
		//   grant    赠送 → 全部计入赠送余额（可带有效期）
		//   reduce   扣减 → 取负，billingApply 内部优先扣赠送
		// 未传 action 时按 recharge 处理（兼容只传 amount 的老调用方）。
		action := strings.ToLower(strings.TrimSpace(strOf(body, "action")))
		if action == "" {
			action = "recharge"
		}

		delta := amount
		grantPart := 0.0
		expireDays := 0
		switch action {
		case "recharge":
			// 全部计入普通余额：grantPart 保持 0
		case "grant":
			grantPart = amount
			expireDays = appInt(body, "expire_days")
		case "reduce":
			delta = -amount
		default:
			apiErr(w, "参数错误：未知操作 "+action, 400)
			return
		}

		operator := sess.Name
		before := s.App.UserBalance(uid)
		s.App.BalanceAdjustPart(uid, delta, grantPart, expireDays, remark, operator)
		after := s.App.UserBalance(uid)
		apiOK(w, map[string]any{
			"balance": after,
			"changed": after - before,
			"action":  action,
		})

	case "balance_logs":
		page := maxI(1, app.AtoiSafe(r.URL.Query().Get("page")))
		limit := 50
		offset := (page - 1) * limit
		whereSQL := "1=1"
		args := []any{}
		if v := queryUserID(r); v > 0 {
			whereSQL += " AND l.user_id = ?"
			args = append(args, v)
		}
		total := 0
		if row, err := s.App.DB.QueryRow("SELECT COUNT(*) c FROM balance_logs l WHERE "+whereSQL, args...); err == nil {
			total = intOfAny(row, "c")
		}
		listArgs := append(append([]any{}, args...), limit, offset)
		rows, _ := s.App.DB.Query(
			`SELECT l.id, l.user_id, l.client_key_id, l.type, l.amount, l.balance_after,
			        l.grant_part, l.model, l.source_id, l.prompt_tokens, l.completion_tokens,
			        l.cached_tokens, l.remark, l.operator, l.created_at, u.username
			 FROM balance_logs l LEFT JOIN users u ON u.id = l.user_id
			 WHERE `+whereSQL+` ORDER BY l.id DESC LIMIT ? OFFSET ?`, listArgs...)
		list := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			list = append(list, map[string]any{
				"id":                appInt(row, "id"),
				"user_id":           appInt(row, "user_id"),
				"username":          strOf(row, "username"),
				"client_key_id":     nullableIntValue(row, "client_key_id"),
				"type":              strOf(row, "type"),
				"amount":            floatOfAny(row["amount"]),
				"balance_after":     floatOfAny(row["balance_after"]),
				"grant_part":        floatOfAny(row["grant_part"]),
				"model":             strOf(row, "model"),
				"source_id":         nullableIntValue(row, "source_id"),
				"prompt_tokens":     appInt(row, "prompt_tokens"),
				"completion_tokens": appInt(row, "completion_tokens"),
				"cached_tokens":     appInt(row, "cached_tokens"),
				"remark":            strOf(row, "remark"),
				"operator":          strOf(row, "operator"),
				"created_at":        strOf(row, "created_at"),
			})
		}
		pages := (total + limit - 1) / limit
		if pages < 1 {
			pages = 1
		}
		apiOK(w, map[string]any{"logs": list, "total": total, "page": page,
			"pages": pages, "limit": limit})

	case "key_quotas":
		// 支持按用户筛选：前端 admin-user-billing.js 传的是 uid=，
		// 早期这里既不读 uid 也不读 user_id，筛选条件被静默忽略——
		// 管理员点了「某用户的密钥配额」却看到全站所有密钥。
		whereSQL := "1=1"
		args := []any{}
		if uid := queryUserID(r); uid > 0 {
			whereSQL += " AND k.user_id = ?"
			args = append(args, uid)
		}
		rows, _ := s.App.DB.Query(
			`SELECT k.id, k.name, k.quota_limit, k.quota_used, u.username
			 FROM client_keys k LEFT JOIN users u ON u.id = k.user_id
			 WHERE `+whereSQL+` ORDER BY k.id DESC`, args...)
		list := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			list = append(list, map[string]any{
				"id":          appInt(row, "id"),
				"name":        strOf(row, "name"),
				"username":    strOf(row, "username"),
				"quota_limit": floatOfAny(row["quota_limit"]),
				"quota_used":  floatOfAny(row["quota_used"]),
			})
		}
		apiOK(w, map[string]any{"keys": list})

	case "key_quota_set":
		body, _ := decodeJSONBody(r)
		keyID := appInt(body, "id")
		limit := floatOfAny(body["quota_limit"])
		if limit < 0 {
			apiErr(w, "封顶不能为负", 400)
			return
		}
		affected, _, err := s.App.DB.Exec("UPDATE client_keys SET quota_limit = ? WHERE id = ?", limit, keyID)
		if err != nil || affected == 0 {
			apiErr(w, "密钥不存在", 400)
			return
		}
		s.App.CacheClear("keys")
		apiOK(w, map[string]any{"quota_limit": limit})
	}
}

// ---------------------------------------------------------------- 费率

// adminPrices 费率列表 / 保存 / 删除 / 计费开关
//
// 价格组相关接口（price_models / price_group_save / price_group_assign）
// 拆在 adminpricegroups.go，这里统一转发，保持「一个 route 一个入口」。
func (s *Server) adminPrices(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "price_models", "price_group_save", "price_group_assign":
		s.adminPriceGroups(w, r, route, sess)
		return
	}
	switch route {
	case "billing_switch":
		body, _ := decodeJSONBody(r)
		// 字段名必须是 enforce：前端 admin-prices.js 提交的是 { enforce: 0|1 }，
		// 早期读 billing_enforce 导致切换永远写回 0（后台点「开启拦截」实际没生效）。
		enforced := boolToIntVal(body["enforce"])
		if _, ok := body["enforce"]; !ok {
			// 兼容旧客户端仍传 billing_enforce
			enforced = boolToIntVal(body["billing_enforce"])
		}
		if err := s.App.SettingPut("billing_enforce", itoa(enforced)); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		apiOK(w, map[string]any{"billing_enforce": enforced})

	case "price_list":
		rows, _ := s.App.DB.Query(
			`SELECT id, source_id, model, input_price, output_price, cached_price,
			        input_price_offpeak, output_price_offpeak, cached_price_offpeak,
			        enabled, remark
			 FROM price_rules ORDER BY id ASC`)
		list := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			list = append(list, map[string]any{
				"id":                   appInt(row, "id"),
				"source_id":            nullableIntValue(row, "source_id"),
				"model":                strOf(row, "model"),
				"input_price":          floatOfAny(row["input_price"]),
				"output_price":         floatOfAny(row["output_price"]),
				"cached_price":         floatOfAny(row["cached_price"]),
				"input_price_offpeak":  nullableFloatValue(row, "input_price_offpeak"),
				"output_price_offpeak": nullableFloatValue(row, "output_price_offpeak"),
				"cached_price_offpeak": nullableFloatValue(row, "cached_price_offpeak"),
				"enabled":              appInt(row, "enabled"),
				"remark":               strOf(row, "remark"),
			})
		}
		apiOK(w, map[string]any{
			"rules": list,
			"unit":  app.BillingTokensPerUnit,
			// 字段名必须是 enforce：前端 admin-prices.js 读 d.enforce 决定
			// 「拦截已开启/已关闭」按钮文案，用 billing_enforce 会让它永远显示已关闭。
			"enforce": s.App.SettingInt("billing_enforce", 0),
		})

	case "price_save":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		model := strings.TrimSpace(strOf(body, "model"))
		if model == "" {
			apiErr(w, "模型名不能为空", 400)
			return
		}
		input := floatOfAny(body["input_price"])
		output := floatOfAny(body["output_price"])
		cached := floatOfAny(body["cached_price"])
		// 录入校验：0 ~ 100000（元/百万 token）
		for _, v := range []float64{input, output, cached} {
			if v < 0 || v > 100000 {
				apiErr(w, "单价必须在 0 ~ 100000 之间（元/百万 token）", 400)
				return
			}
		}
		var sourceID any
		if sid := appInt(body, "source_id"); sid > 0 {
			sourceID = sid
		}
		affected, _, err := s.App.DB.Exec(
			`UPDATE price_rules SET source_id=?, input_price=?, output_price=?, cached_price=?,
			        input_price_offpeak=?, output_price_offpeak=?, cached_price_offpeak=?,
			        enabled=?, remark=?
			 WHERE model=?`,
			sourceID, input, output, cached,
			nullableFloatAny(body["input_price_offpeak"]),
			nullableFloatAny(body["output_price_offpeak"]),
			nullableFloatAny(body["cached_price_offpeak"]),
			boolToIntVal(body["enabled"]), strOf(body, "remark"), model)
		if err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		if affected == 0 {
			_, lastID, err := s.App.DB.Exec(
				`INSERT INTO price_rules
					(source_id, model, input_price, output_price, cached_price,
					 input_price_offpeak, output_price_offpeak, cached_price_offpeak, enabled, remark)
				 VALUES (?,?,?,?,?,?,?,?,?,?)`,
				sourceID, model, input, output, cached,
				nullableFloatAny(body["input_price_offpeak"]),
				nullableFloatAny(body["output_price_offpeak"]),
				nullableFloatAny(body["cached_price_offpeak"]),
				boolToIntVal(body["enabled"]), strOf(body, "remark"))
			if err != nil {
				apiErr(w, "保存失败", 500)
				return
			}
			apiOK(w, map[string]any{"id": lastID})
			return
		}
		apiOK(w, map[string]any{})

	case "price_delete":
		body, _ := decodeJSONBody(r)
		id := appInt(body, "id")
		affected, _, err := s.App.DB.Exec("DELETE FROM price_rules WHERE id = ?", id)
		if err != nil || affected == 0 {
			apiErr(w, "规则不存在", 400)
			return
		}
		apiOK(w, map[string]any{})
	}
}

// ---------------------------------------------------------------- 卡密

// adminRedeem 卡密管理
func (s *Server) adminRedeem(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "redeem_list":
		rows, _ := s.App.DB.Query(
			`SELECT r.id, r.code, r.amount, r.kind, r.batch_no, r.status, r.used_by, r.used_at,
			        r.used_ip, r.created_at, r.grant_expire_days, u.username
			 FROM redeem_codes r LEFT JOIN users u ON u.id = r.used_by
			 ORDER BY r.id DESC LIMIT 200`)
		list := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			list = append(list, map[string]any{
				"id":         appInt(row, "id"),
				"code":       strOf(row, "code"),
				"amount":     floatOfAny(row["amount"]),
				"kind":       appInt(row, "kind"),
				"batch_no":   strOf(row, "batch_no"),
				"status":     appInt(row, "status"),
				"used_by":    nullableIntValue(row, "used_by"),
				"username":   strOf(row, "username"),
				// 前端 admin-redeem.js 读的是 used_by_name 渲染「兑换者」列：
				// 只给 username 的话那一列永远显示「—」（前后端字段名错配）。
				"used_by_name": strOf(row, "username"),
				"used_at":    strOf(row, "used_at"),
				"used_ip":    strOf(row, "used_ip"),
				"created_at": strOf(row, "created_at"),
				// 赠送有效期天数：前端在「计入」列后展示，便于核对这批卡什么时候过期
				"grant_expire_days": appInt(row, "grant_expire_days"),
			})
		}
		// 契约对齐 PHP redeem.php：前端 admin-redeem.js 读 d.codes / d.page / d.pages / d.stat
		// 并按 stat 渲染「已用/未用」统计，缺这些字段分页器与统计都失效。
		statRows, _ := s.App.DB.Query(
			`SELECT status, COUNT(*) n, COALESCE(SUM(amount),0) s
			 FROM redeem_codes GROUP BY status`)
		stat := []map[string]any{}
		for _, x := range statRows {
			stat = append(stat, map[string]any{
				"status": appInt(x, "status"),
				"n":      appInt(x, "n"),
				"s":      floatOfAny(x["s"]),
			})
		}
		totalCnt := 0
		if row, err := s.App.DB.QueryRow("SELECT COUNT(*) c FROM redeem_codes"); err == nil {
			totalCnt = intOfAny(row, "c")
		}
		per := 50
		pages := (totalCnt + per - 1) / per
		if pages < 1 {
			pages = 1
		}
		page := maxI(1, app.AtoiSafe(r.URL.Query().Get("page")))
		if page > pages {
			page = pages
		}
		apiOK(w, map[string]any{
			"codes": list,
			"total": totalCnt,
			"page":  page,
			"pages": pages,
			"stat":  stat,
		})

	case "redeem_create":
		body, _ := decodeJSONBody(r)
		amount := floatOfAny(body["amount"])
		if amount <= 0 {
			apiErr(w, "金额必须大于 0", 400)
			return
		}
		count := maxI(1, appInt(body, "count"))
		if count > 100 {
			count = 100
		}
		kind := appInt(body, "kind") // 1=赠送额度 0=充值额度
		// 赠送金额有效期（仅 kind=1 有意义）
		//
		// 入参两种写法：
		//   expire_days 已换算好的天数（前端把「数量 + 单位」换算后传）
		//   expire_value + expire_unit 原始数量与单位（供其它调用方直接用）
		//
		// 上限按单位夹紧（时≤24、分≤1440、秒≤86400、天≤3650、年≤10），
		// 换算后的天数再统一夹到 0..3650：0 = 永不过期。
		expireDays := 7 // 默认 7 天（需求指定）
		if kind == 1 {
			if _, ok := body["expire_days"]; ok {
				expireDays = appInt(body, "expire_days")
			} else if _, ok := body["expire_value"]; ok {
				unit := strings.TrimSpace(strOf(body, "expire_unit"))
				expireDays = redeemExpireDaysToUnitDays(appInt(body, "expire_value"), unit)
			}
			if expireDays < 0 {
				expireDays = 0
			}
			if expireDays > 3650 {
				expireDays = 3650
			}
		}
		// 批次号：一次创建的所有码共享同一个批次，便于日后按批作废/对账。
		// 表里 batch_no 列早就存在，但此前插入时没写，导致前端显示 undefined。
		batchNo := strings.ToUpper(randomHex(16))
		codes := make([]string, 0, count)
		for i := 0; i < count; i++ {
			code := strings.ToUpper(randomHex(16))
			if _, _, err := s.App.DB.Exec(
				"INSERT INTO redeem_codes (code, amount, kind, batch_no, status, grant_expire_days) VALUES (?,?,?,?,0,?)",
				code, amount, kind, batchNo, expireDays); err != nil {
				continue
			}
			codes = append(codes, code)
		}
		// 返回 amount / batch_no：前端 admin-redeem.js 的 showCodes() 要显示
		// 「已生成 N 张 · ¥金额」与批次号，缺这两个字段会显示 ¥undefined。
		apiOK(w, map[string]any{
			"codes":             codes,
			"count":             len(codes),
			"amount":            amount,
			"batch_no":          batchNo,
			"kind":              kind,
			"grant_expire_days": expireDays,
		})

	case "redeem_void":
		body, _ := decodeJSONBody(r)
		id := appInt(body, "id")
		// 只能作废未使用的卡密
		affected, _, err := s.App.DB.Exec(
			"UPDATE redeem_codes SET status = 2 WHERE id = ? AND status = 0", id)
		if err != nil || affected == 0 {
			apiErr(w, "卡密不存在或已被使用", 400)
			return
		}
		apiOK(w, map[string]any{})

	case "redeem_delete":
		// 批量删除卡密记录（2026-11-24）
		//
		// 语义（按需求）：
		//   · **未使用**（status=0）→ 真正删除记录（库存占用清理）
		//   · **已使用**（status=1）→ 只删记录，**绝不回退用户余额**
		//   · 已作废（status=2）→ 同未使用，真删
		//
		// 为什么已用也不回退：卡密兑换时已经写了 balance_logs 流水并加过余额，
		// 那是真实发生的资金变动。删除卡密只是清理「这条库存记录」，
		// 把它当作退款会让账目与流水对不上（用户白拿钱）。
		// 需求原话：「被使用的就不给他回退掉，因为本身就是为了清理库存占用」。
		//
		// 参数 ids 为 id 数组；单条删除也走这里（前端统一调用）。
		body, _ := decodeJSONBody(r)
		rawIDs, _ := body["ids"].([]any)
		ids := make([]int, 0, len(rawIDs))
		for _, v := range rawIDs {
			if n := intOfAny(map[string]any{"v": v}, "v"); n > 0 {
				ids = append(ids, n)
			}
		}
		if len(ids) == 0 {
			apiErr(w, "请选择要删除的卡密", 400)
			return
		}
		// 上限保护：一次最多 500 条，避免误传超大数组把连接占死
		if len(ids) > 500 {
			apiErr(w, "一次最多删除 500 条", 400)
			return
		}
		// 逐条统计（用于回显「删了几条、其中几条已用」），并参数化拼接 IN
		placeholders := make([]string, len(ids))
		args := make([]any, len(ids))
		for i, id := range ids {
			placeholders[i] = "?"
			args[i] = id
		}
		// 先数一下将要删掉多少已使用的（仅用于返回信息，不影响行为）
		usedCnt := 0
		if row, err := s.App.DB.QueryRow(
			"SELECT COUNT(*) c FROM redeem_codes WHERE status = 1 AND id IN ("+
				strings.Join(placeholders, ",")+")", args...); err == nil {
			usedCnt = intOfAny(row, "c")
		}
		res, _, err := s.App.DB.Exec(
			"DELETE FROM redeem_codes WHERE id IN ("+strings.Join(placeholders, ",")+")", args...)
		if err != nil {
			apiErr(w, "删除失败", 500)
			return
		}
		apiOK(w, map[string]any{
			"deleted": res,
			"used":    usedCnt,
			"note":    "已使用的卡密仅删除记录，余额与流水不回退",
		})
	}
}

// ---------------------------------------------------------------- 设置

// adminSettings 系统设置（注册/会话/营销/命名/路由/调试）
func (s *Server) adminSettings(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "register_status":
		// 对齐 PHP：附带最近 20 条注册记录（前端据此展示注册来源 IP）
		recent := []map[string]any{}
		if rows, err := s.App.DB.Query(
			`SELECT username, ip, created_at FROM user_registrations ORDER BY id DESC LIMIT 20`); err == nil {
			for _, x := range rows {
				recent = append(recent, map[string]any{
					"username":   strOf(x, "username"),
					"ip":         strOf(x, "ip"),
					"created_at": strOf(x, "created_at"),
				})
			}
		}
		apiOK(w, map[string]any{
			"enabled": boolInt(s.App.SettingGet("register_enabled", "0") == "1"),
			"recent":  recent,
		})
	case "register_set":
		body, _ := decodeJSONBody(r)
		v := boolToIntVal(body["enabled"])
		if err := s.App.SettingPut("register_enabled", itoa(v)); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		apiOK(w, map[string]any{"enabled": v == 1})

	case "session_settings":
		apiOK(w, map[string]any{
			"idle_timeout": s.App.SettingInt("session_idle_timeout", 0),
		})
	case "session_set":
		body, _ := decodeJSONBody(r)
		mins := appInt(body, "idle_timeout")
		if mins < 0 || mins > 10080 {
			apiErr(w, "超时必须在 0 ~ 10080 分钟之间", 400)
			return
		}
		s.App.SettingPut("session_idle_timeout", itoa(mins))
		apiOK(w, map[string]any{"idle_timeout": mins})

	case "marketing_settings":
		apiOK(w, map[string]any{
			"signup_bonus":    s.App.SettingGet("signup_bonus", "0"),
			"checkin_enabled": s.App.SettingGet("checkin_enabled", "0"),
			"checkin_min":     s.App.SettingGet("checkin_min", "0"),
			"checkin_max":     s.App.SettingGet("checkin_max", "0"),
			// 赠送额度默认有效期（天，0 = 永久）。
			// 只对「新入账且未单独指定有效期」的赠送生效，不改写已有批次。
			"grant_expire_days": s.App.SettingInt(app.SettingGrantExpireDays, 0),
		})
	case "marketing_set":
		body, _ := decodeJSONBody(r)
		for _, k := range []string{"signup_bonus", "checkin_enabled", "checkin_min", "checkin_max"} {
			if v, ok := body[k]; ok {
				s.App.SettingPut(k, itoa(intOfAny(map[string]any{"v": v}, "v")))
			}
		}
		// 金额字段用原始字符串以保留小数
		for _, k := range []string{"signup_bonus", "checkin_min", "checkin_max"} {
			if v, ok := body[k]; ok {
				s.App.SettingPut(k, formatFloatAny(v))
			}
		}
		// 赠送默认有效期：整数天数，夹紧到 0~3650（0 = 永久，10 年已足够表达「长期」）。
		// 上限存在是为了挡住误输入（如手滑打成 99999 天）。
		if v, ok := body["grant_expire_days"]; ok {
			n := intOfAny(map[string]any{"v": v}, "v")
			if n < 0 {
				n = 0
			}
			if n > 3650 {
				n = 3650
			}
			s.App.SettingPut(app.SettingGrantExpireDays, itoa(n))
		}
		apiOK(w, map[string]any{})

	case "naming_settings":
		// 契约必须与 PHP api/admin-routes/settings.php 的 naming_settings 完全一致：
		// 前端 admin-settings.js 读 n.mode / n.modes / n.examples 渲染单选按钮和示例，
		// 早期这里返回 naming_mode/expose_bare_model_ids，单选组因此渲染成空。
		apiOK(w, map[string]any{
			"mode":     s.App.NamingMode(),
			"modes":    namingModeMeta(),
			"examples": s.namingExamples(),
		})
	case "naming_set":
		body, _ := decodeJSONBody(r)
		if v := strOf(body, "naming_mode"); v != "" {
			valid := false
			for _, m := range app.NamingModes {
				if m == v {
					valid = true
					break
				}
			}
			if !valid {
				apiErr(w, "命名模式取值非法", 400)
				return
			}
			s.App.SettingPut("naming_mode", v)
		}
		if v, ok := body["expose_bare_model_ids"]; ok {
			s.App.SettingPut("expose_bare_model_ids", itoa(boolToIntVal(v)))
		}
		apiOK(w, map[string]any{})

	case "routing_settings":
		// 契约对齐 PHP：前端 admin-settings-routing.js 读 use_abilities / expose_bare，
		// 早期返回 route_use_abilities/failover_max_sources，路由开关页因此完全失效。
		apiOK(w, map[string]any{
			"use_abilities": s.App.SettingInt("route_use_abilities", 0),
			"expose_bare":   s.App.SettingInt("expose_bare", 1),
			// 第14条：会话粘性 / 密钥独占的**全局默认值**。
			// 源级可在渠道弹窗里覆盖（三态 -1/0/1），这里是「没覆盖时用哪个」。
			"session_affinity": s.App.SettingInt(app.SettingSessionAffinity, 0),
			"key_exclusive":    s.App.SettingInt(app.SettingKeyExclusive, 0),
			// 自用模式：开启后注册/余额/等级/卡密等运营功能整体下线
			"self_use_mode": s.App.SettingInt(app.SettingSelfUseMode, 0),
		})
	case "self_use_set":
		// 自用模式开关（独立路由，不塞进 routing_set）
		//
		// 为什么不并进 routing_set：那是「路由策略」的语义，自用模式影响的是
		// 整个站点形态（页面/接口/后台菜单），语义完全不同；独立路由也让
		// 前端那个开关的保存动作与其它开关互不牵连。
		body, _ := decodeJSONBody(r)
		if v, ok := body["self_use_mode"]; ok {
			on := boolToIntVal(v)
			if err := s.App.SettingPut(app.SettingSelfUseMode, itoa(on)); err != nil {
				apiErr(w, "保存失败", 500)
				return
			}
			// 顺带收口注册开关：自用模式下不应还能开放注册。
			// 只「关」不「开」——关闭自用模式时不擅自帮管理员打开注册，
			// 那是另一个独立的决定（他可能本来就想要关闭注册的公开站）。
			if on == 1 {
				s.App.SettingPut("register_enabled", "0")
			}
			apiOK(w, map[string]any{"self_use_mode": on})
			return
		}
		apiErr(w, "缺少 self_use_mode 参数", 400)
	case "routing_set":
		body, _ := decodeJSONBody(r)
		if v, ok := body["route_use_abilities"]; ok {
			s.App.SettingPut("route_use_abilities", itoa(boolToIntVal(v)))
		}
		if v, ok := body["failover_max_sources"]; ok {
			n := intOfAny(map[string]any{"v": v}, "v")
			if n < 1 {
				n = 1
			}
			if n > 8 {
				n = 8
			}
			s.App.SettingPut("failover_max_sources", itoa(n))
		}
		// 第14条全局默认开关（0/1）
		for _, k := range []string{app.SettingSessionAffinity, app.SettingKeyExclusive} {
			if v, ok := body[k]; ok {
				s.App.SettingPut(k, itoa(boolToIntVal(v)))
			}
		}
		// 站点形态开关：并进 routing_set，**不单独暴露一个路由名**（2026-11-24）
		//
		// 为什么不单开路由：前端 JS 里出现 /route=self_use_set 这样的字符串，
		// 本身就在提示「有个叫自用模式的东西」。并进已有的 routing_set 后，
		// 前端只需多发一个普通字段，源码里没有任何额外提示。
		//
		// 同时保留原先的 self_use_set 路由（运维脚本/旧书签仍可用），两条路径
		// 写同一个键，互不冲突。
		if v, ok := body["self_use_mode"]; ok {
			on := boolToIntVal(v)
			if err := s.App.SettingPut(app.SettingSelfUseMode, itoa(on)); err != nil {
				apiErr(w, "保存失败", 500)
				return
			}
			if on == 1 {
				s.App.SettingPut("register_enabled", "0")
			}
		}
		apiOK(w, map[string]any{})

	case "debug_status":
		// 字段名必须与 PHP api/admin-routes/settings.php 完全一致：
		// 前端 admin-settings-basics.js 读的是 enabled / config_default / log_bytes，
		// 早期这里回的是 config_debug / runtime_on，导致开关永远渲染成「已关闭」，
		// 管理员会误以为开关没保存（切页面后看起来又自动关了）。
		flagOn := s.App.RuntimeDebugOn()
		logBytes := 0
		if fi, err := os.Stat(filepath.Join(s.App.Cfg.RuntimeDir, "debug.log")); err == nil {
			logBytes = int(fi.Size())
		}
		apiOK(w, map[string]any{
			"enabled":        boolInt(s.App.Cfg.Debug || flagOn),
			"config_default": boolInt(s.App.Cfg.Debug),
			"flag_file":      boolInt(flagOn),
			"log_bytes":      logBytes,
		})
	case "debug_set":
		body, _ := decodeJSONBody(r)
		on := boolToIntVal(body["enabled"]) == 1
		if err := s.App.SetRuntimeDebug(on); err != nil {
			apiErr(w, "保存失败", 500)
			return
		}
		// 立即同步到请求处理层：否则「点了开关但仍看不到原始错误」，
		// 管理员会以为开关没生效（必须重启才生效在后台是不可接受的）
		SetDebug(on || s.App.Cfg.Debug)
		apiOK(w, map[string]any{"runtime_on": on})
	}
}

// ---------------------------------------------------------------- 工具

func nullableIntValue(m map[string]any, k string) *int {
	v, ok := m[k]
	if !ok || v == nil {
		return nil
	}
	n := intOfAny(m, k)
	return &n
}

func nullableFloatValue(m map[string]any, k string) *float64 {
	v, ok := m[k]
	if !ok || v == nil {
		return nil
	}
	f := floatOfAny(v)
	return &f
}

func nullableFloatAny(v any) any {
	if v == nil {
		return nil
	}
	return floatOfAny(v)
}

func formatFloatAny(v any) string {
	return app.FmtMoney(floatOfAny(v), 6)
}

func toIntList(v any) []int {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]int, 0, len(arr))
	for _, x := range arr {
		n := intOfAny(map[string]any{"v": x}, "v")
		if n > 0 {
			out = append(out, n)
		}
	}
	return out
}

func maxI(a, b int) int {
	if a > b {
		return a
	}
	return b
}

var _ = json.Marshal
var _ = time.Now

// ---------------------------------------------------------------- 代理

// adminProxy 代理与 mihomo 管理
func (s *Server) adminProxy(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "proxy_get":
		apiOK(w, s.App.ProxyGet())

	case "proxy_save":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		cfg := app.ProxyConfig{
			Mode:              defaultStr(strOf(body, "mode"), "manual"),
			Type:              strOf(body, "type"),
			Host:              strOf(body, "host"),
			Port:              appInt(body, "port"),
			User:              strOf(body, "user"),
			Pass:              strOf(body, "pass"),
			TunEnable:         boolToIntVal(body["tun_enable"]) == 1,
			SpeedTestInterval: appInt(body, "speed_test_interval"),
			SpeedTestURL:      strOf(body, "speed_test_url"),
		}
		// sub_url 可以是字符串（换行/逗号分隔）或数组
		switch v := body["sub_url"].(type) {
		case string:
			for _, u := range strings.FieldsFunc(v, func(c rune) bool {
				return c == '\n' || c == '\r' || c == ','
			}) {
				if u = strings.TrimSpace(u); u != "" {
					cfg.SubURL = append(cfg.SubURL, u)
				}
			}
		case []any:
			for _, u := range v {
				if str, ok := u.(string); ok && strings.TrimSpace(str) != "" {
					cfg.SubURL = append(cfg.SubURL, str)
				}
			}
		}
		if err := s.App.ProxySave(cfg); err != nil {
			apiErr(w, err.Error(), 400)
			return
		}
		apiOK(w, map[string]any{})

	case "mihomo_control":
		body, _ := decodeJSONBody(r)
		action := defaultStr(strOf(body, "action"), "status")
		msg, err := s.App.MihomoControl(action)
		if err != nil {
			apiErr(w, err.Error(), 400)
			return
		}
		apiOK(w, map[string]any{
			"message": msg,
			"running": app.ProxyMihomoRunning(),
		})

	case "proxy_nodes":
		running, nodes, groups, aiNow := s.App.MihomoNodes()
		apiOK(w, map[string]any{
			"running": running,
			"nodes":   nodes,
			"groups":  groups,
			"ai_now":  aiNow,
		})

	case "proxy_node_select":
		body, _ := decodeJSONBody(r)
		group := defaultStr(strOf(body, "group"), "AI服务")
		node := strings.TrimSpace(strOf(body, "node"))
		if node == "" {
			apiErr(w, "节点名不能为空", 400)
			return
		}
		if !s.App.MihomoSelect(group, node) {
			apiErr(w, "切换节点失败（mihomo 未运行或节点不存在）", 500)
			return
		}
		apiOK(w, map[string]any{"now": node})
	}
}

// adminRelayList 反代渠道列表（源 + 账号标签）
func (s *Server) adminRelayList(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	relayProtocols := []string{"trae", "kiro", "workbuddy", "gemini-cli", "qoder", "qwen-code", "iflow"}
	ph := make([]string, len(relayProtocols))
	args := make([]any, len(relayProtocols))
	for i, p := range relayProtocols {
		ph[i] = "?"
		args[i] = p
	}
	rows, err := s.App.DB.Query(
		`SELECT id, name, protocol, status, tier, base_url, models, priority, user_id
		 FROM api_sources WHERE protocol IN (`+strings.Join(ph, ",")+`) ORDER BY priority ASC, id ASC`, args...)
	if err != nil {
		apiErr(w, "查询失败", 500)
		return
	}
	// 状态缓存一次性读全：列表要按账号展示积分/签到，逐账号查库会放大成 N×M 次查询
	states := s.App.RelayStateAll()
	list := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		// relay_status 只用来数「每协议启用了几个源」，不需要账号投影（省一次解密）
		if route == "relay_status" {
			list = append(list, map[string]any{
				"id":       appInt(row, "id"),
				"name":     strOf(row, "name"),
				"protocol": strOf(row, "protocol"),
				"status":   appInt(row, "status"),
				"models":   strOf(row, "models"),
			})
			continue
		}
		list = append(list, s.relaySourceItem(row, states))
	}
	if route == "relay_status" {
		// relay_status 的 items 是「协议自检行」，不是源列表！
		//
		// 前端 admin-relay-probe-render.js 每行读的是：
		//   id/name/note/credential/auth_kind/impl_files{total,present,missing}/
		//   sources{enabled,total}/models/probe
		// 早期把源列表直接塞进 items，字段全对不上，协议自检表显示
		// 「0 / 0 缺失」（表现为反代渠道页残缺）。源列表由 relay_sources 提供。
		apiOK(w, map[string]any{
			"items":   s.relayProtocolItems(list),
			"network": s.relayNetworkState(),
		})
		return
	}
	// relay_sources：PHP 侧契约是 items + total
	apiOK(w, map[string]any{"items": list, "total": len(list)})
}

// relayNetworkState 网络状态（对齐 PHP relay_network_state）
//
// 前端用它显示「出口是否在海外」的提示条，缺字段不影响列表渲染，
// 但必须给出一致的形状，避免前端读 undefined 报错。
func (s *Server) relayNetworkState() map[string]any {
	return map[string]any{
		"overseas": false,
		"checked":  0,
		"state":    "unknown",
	}
}

// ---------------------------------------------------------------- 命名模式（naming_settings 支撑）

// namingModeMeta 四种命名模式的文案（与 PHP settings.php 的 modes 字段逐字一致）
//
// 前端直接把这些字符串渲染给管理员看，措辞不同会让两套实现的界面不一致。
func namingModeMeta() map[string]any {
	return map[string]any{
		"english": map[string]any{
			"label": "档位英文（默认）",
			"note":  "调用必须以档位前缀开头（free/mid/high/paid）",
		},
		"english2": map[string]any{
			"label": "英文直白",
			"note":  "调用必须以档位前缀开头（free/standard/premium/paid）",
		},
		"chinese": map[string]any{
			"label": "中文档位",
			"note":  "调用必须以档位前缀开头（免费/中等/高级/付费）",
		},
		"family": map[string]any{
			"label": "模型族",
			"note":  "族名按模型自动生成；档位由密钥类型决定，同名跨档报错",
		},
	}
}

// namingExamples 各模式下前几个模型的实际 ID 示例（对齐 PHP naming_settings 的 examples）
//
// 取启用中的源、按 priority 排序，最多 4 个去重模型；
// 每个示例给出四种模式下的完整调用名，让管理员一眼看出改名后长什么样。
func (s *Server) namingExamples() []map[string]any {
	rows, err := s.App.DB.Query(
		`SELECT tier, models FROM api_sources WHERE status = 1 ORDER BY priority ASC, id ASC`)
	if err != nil {
		return []map[string]any{}
	}
	// 四种模式各自的档位前缀（顺序：free/mid/high/paid 等）
	prefixByMode := map[string][4]string{
		"english":  {"free", "mid", "high", "paid"},
		"english2": {"free", "standard", "premium", "paid"},
		"chinese":  {"免费", "中等", "高级", "付费"},
	}
	out := make([]map[string]any, 0, 4)
	seen := map[string]bool{}
	for _, row := range rows {
		var models []string
		if err := json.Unmarshal([]byte(strOf(row, "models")), &models); err != nil {
			continue
		}
		tier := appInt(row, "tier")
		if tier < 0 || tier > 3 {
			tier = 0
		}
		for _, m := range models {
			if m == "*" || m == "" || seen[m] {
				continue
			}
			seen[m] = true
			ids := map[string]any{}
			for mode, prefixes := range prefixByMode {
				ids[mode] = prefixes[tier] + "/" + m
			}
			// family 模式：族名/模型名
			ids["family"] = app.FamilyPrefixForModel(m) + "/" + m
			out = append(out, map[string]any{
				"model": m,
				"tier":  tier,
				"ids":   ids,
			})
			if len(out) >= 4 {
				return out
			}
		}
	}
	return out
}

// parseLogTime 解析日志时间字符串为 Unix 秒（对齐 PHP strtotime）
//
// 只处理本项目实际出现的两种格式；解析失败返回 0，
// 调用方按「当日 00:00:00」兜底不会 panic。
func parseLogTime(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t.Unix()
		}
	}
	return 0
}

// ---------------------------------------------------------------- 反代协议自检（relay_status 支撑）

// relayProtocolItems 组装协议自检行（对齐 PHP relay_status_items）
//
// sources 的 enabled/total 从源列表统计；models 取该协议所有源里的模型并集
// 再与 model_catalog 求交（PHP 同样用 catalog 过滤，避免展示未上架的模型）。
func (s *Server) relayProtocolItems(sources []map[string]any) []map[string]any {
	// 协议 → 启用/总数
	type cnt struct{ enabled, total int }
	stats := map[string]*cnt{}
	for _, it := range sources {
		proto, _ := it["protocol"].(string)
		if proto == "" {
			continue
		}
		if stats[proto] == nil {
			stats[proto] = &cnt{}
		}
		stats[proto].total++
		if appInt(map[string]any{"v": it["status"]}, "v") == 1 {
			stats[proto].enabled++
		}
	}

	// model_catalog 白名单
	catalog := map[string]bool{}
	if rows, err := s.App.DB.Query("SELECT model_name FROM model_catalog"); err == nil {
		for _, r := range rows {
			catalog[strOf(r, "model_name")] = true
		}
	}

	out := make([]map[string]any, 0, len(relayProtocols))
	for _, meta := range relayProtocols {
		id := meta.ID

		// 该协议所有源的模型并集
		modelSet := map[string]bool{}
		for _, it := range sources {
			if proto, _ := it["protocol"].(string); proto != id {
				continue
			}
			var ms []string
			if json.Unmarshal([]byte(strOf(it, "models")), &ms) != nil {
				continue
			}
			for _, m := range ms {
				if m != "" && (len(catalog) == 0 || catalog[m]) {
					modelSet[m] = true
				}
			}
		}

		st := stats[id]
		enabled, total := 0, 0
		if st != nil {
			enabled, total = st.enabled, st.total
		}

		out = append(out, map[string]any{
			"id":          id,
			"name":        meta.Name,
			"note":        meta.Note,
			"credential":  meta.Credential,
			"default_url": meta.DefaultURL,
			"auth_kind":   meta.AuthKind,
			"impl_files":  relayImplFiles(meta.FilePrefix, meta.Expected),
			"sources":     map[string]any{"enabled": enabled, "total": total},
			"models":      len(modelSet),
			"probe":       map[string]any{"state": "unknown", "checked_at": 0},
		})
	}
	return out
}

// relayImplFiles 统计某协议的实现文件
//
// 判据与 PHP 侧**刻意不同**：PHP 一个功能一个文件（workbuddy-auth.php /
// workbuddy-refresh.php / ...），Go 按包内的职责合并（workbuddy.go 同时含
// auth+refresh，workbuddy_probe.go 含 catalog+probe），文件数天然更少。
// 若照抄 PHP 的「按后缀逐个比对」，Go 会永远显示「缺失 4 个」——
// 那是把架构差异误报成缺陷，管理员会以为渠道没实现完整。
//
// 因此这里只判定「该协议是否有实现」：存在任意以协议前缀命名的实现文件即算完整，
// 并把实际文件列在 present 里，方便对照排障。
func relayImplFiles(prefix string, _ []string) map[string]any {
	base := ""
	if exe, err := os.Executable(); err == nil {
		d := filepath.Dir(exe)
		if filepath.Base(d) == "bin" {
			d = filepath.Dir(d)
		}
		base = filepath.Join(d, "internal", "app")
	}
	if base == "" {
		return map[string]any{"total": 0, "present": 0, "missing": []string{}, "files": []string{}}
	}

	files := []string{}
	entries, _ := os.ReadDir(base)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if strings.HasPrefix(name, prefix+"_") || strings.HasPrefix(name, prefix+"-") ||
			name == prefix+".go" {
			files = append(files, name)
		}
	}
	sort.Strings(files)

	missing := []string{}
	if len(files) == 0 {
		missing = []string{prefix + ".go（未找到该协议的实现文件）"}
	}
	return map[string]any{
		"total":   len(files),
		"present": len(files),
		"missing": missing,
		"files":   files,
	}
}

// redeemExpireDaysToUnitDays 把「数量 + 单位」换算成天数（卡密赠送有效期用）
//
// 单位与上限（需求指定，超限按上限夹紧而不是报错——管理员输入 999 小时
// 时按 24 小时处理，比让保存失败更符合预期）：
//
//	second 秒  最多 86400（= 1 天）
//	minute 分  最多 1440（= 1 天）
//	hour   时  最多 24（= 1 天）
//	day    天  最多 3650（= 10 年）
//	year   年  最多 10
//
// 结果统一成天数（向上取整到至少 1 天，但 0 表示永不过期，必须原样保留）。
func redeemExpireDaysToUnitDays(value int, unit string) int {
	if value < 0 {
		value = 0
	}
	if value == 0 {
		return 0 // 0 = 永不过期
	}
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "second", "s", "秒":
		if value > 86400 {
			value = 86400
		}
		// 秒级有效期不足 1 天时按 1 天算：天数是最小记账粒度
		d := (value + 86399) / 86400
		if d < 1 {
			d = 1
		}
		return d
	case "minute", "min", "分", "分钟":
		if value > 1440 {
			value = 1440
		}
		d := (value + 1439) / 1440
		if d < 1 {
			d = 1
		}
		return d
	case "hour", "h", "时", "小时":
		if value > 24 {
			value = 24
		}
		d := (value + 23) / 24
		if d < 1 {
			d = 1
		}
		return d
	case "year", "y", "年":
		if value > 10 {
			value = 10
		}
		return value * 365
	default: // day / 天 / 空
		if value > 3650 {
			value = 3650
		}
		return value
	}
}
