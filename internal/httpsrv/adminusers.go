// 管理端用户路由：dispatcher + 用户列表查询（读）。
//
// 从 admincore.go 拆出（原文件超 200 行硬上限）；2026-12-07 再次拆分：
// 用户写操作（建号/改档/开反代渠道）移至 adminusers_write.go——原文件已到 240 行死线。
package httpsrv

import (
	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
	"log"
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
		// 2026-12-08：写入目标已从 users.level 改为 users.key_tier_level
		// （等级恒为一）。路由名保留不动，见 adminUsersUserSetTier 的说明。
		s.adminUsersUserSetTier(w, r)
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
		`SELECT id, username, level, key_tier_level, enabled, balance, granted_balance, granted_expire_at,
		        relay_enabled, relay_protocols, is_contributor, rpm_unlimited, created_at,
		        last_login_ip, prev_login_ip, last_login_at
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
			// 可建密钥档位（2026-12-08）：等级恒为一后，这个字段才是
			// 「这个人能用多好的模型」的真正开关，也是跨档加价的基准。
			// 前端 admin-users.js 用它渲染下拉，与 level 分开显示。
			"key_tier_level": appInt(row, "key_tier_level"),
			"key_tier_name":  app.TierName(appInt(row, "key_tier_level")),
			"enabled":        appInt(row, "enabled"),
			// 贡献者标记：管理端建密钥/改档位时，前端据此把「专享」渲染成
			// 只读已勾（专享由贡献者身份派生，不可手动勾选）。
			"is_contributor": appInt(row, "is_contributor"),
			// 反代渠道创建权限（管理员逐用户开通，见 app.UserCanCreateRelaySource）
			"relay_enabled": appInt(row, "relay_enabled"),
			// 已授权的渠道白名单（逗号分隔协议 id）；前端据此回显多选框
			"relay_protocols":   strOf(row, "relay_protocols"),
			"granted_balance":   moneyOf(row["granted_balance"]),
			"topped_up_balance": moneyOf(row["balance"]) - moneyOf(row["granted_balance"]),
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
			// 登录来源（2026-12-11）：管理员在列表里就能看出「这个号最近
			// 从哪儿登的、是不是刚换了地方」，不必点进设置弹窗。
			//
			// 为什么管理端也要有：用户被盗号时往往自己察觉不到，而管理员
			// 看到「同一个账号一天内从三个省份登录」是更早的发现信号。
			"last_login_ip":    strOf(row, "last_login_ip"),
			"prev_login_ip":    strOf(row, "prev_login_ip"),
			"last_login_at":    nullableStrValue(row, "last_login_at"),
			"login_ip_changed": app.LoginIPChanged(row),
		})
	}
	apiOK(w, map[string]any{"users": list})
}

// ---- 合并自 adminusers_part2.go ----

// 本文件由 adminusers.go 按职责拆分而来（原文件超 200 行硬上限）。

// adminUsersUserBatch user_batch 路由分支（从 adminUsers 拆出）
func (s *Server) adminUsersUserBatch(w http.ResponseWriter, r *http.Request) {
	// 用户批量操作（封禁 / 启用 / 删除）
	//
	// 详细决策记录已移入知识库与提交说明。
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
			// 详细决策记录已移入知识库与提交说明。
			var userAffected int64
			if e := s.App.DB.Tx(func(tx *mydb.Tx) error {
				rows, e2 := tx.Query("SELECT id FROM api_sources WHERE user_id = ?", uid)
				if e2 != nil {
					return e2
				}
				for _, row := range rows {
					if _, _, e3 := tx.Exec(
						"DELETE FROM source_keys WHERE source_id = ?", intOfAny(row, "id")); e3 != nil {
						return e3
					}
				}
				for _, q := range []string{
					"DELETE FROM api_sources WHERE user_id = ?",
					"DELETE FROM client_keys WHERE user_id = ?",
					"DELETE FROM user_extra_grant_batches WHERE user_id = ?",
					"DELETE FROM user_tier_plans WHERE user_id = ?",
					"DELETE FROM user_grant_batches WHERE user_id = ?",
					"DELETE FROM balance_logs WHERE user_id = ?",
					"UPDATE redeem_codes SET used_by = NULL WHERE used_by = ?",
				} {
					if _, _, e3 := tx.Exec(q, uid); e3 != nil {
						return e3
					}
				}
				var e4 error
				if userAffected, _, e4 = tx.Exec("DELETE FROM users WHERE id = ?", uid); e4 != nil {
					return e4
				}
				return nil
			}); e == nil && userAffected > 0 {
				done++
			}
		}
	}
	// 用户禁用/删除后其密钥必须即时失效（缓存里还有旧 enabled 状态）
	s.App.CacheClear("keys")
	s.App.CacheClear("sources")
	apiOK(w, map[string]any{"affected": done, "requested": len(ids), "action": action})
}

// adminUsersUserToggle user_toggle 路由分支（从 adminUsers 拆出）
func (s *Server) adminUsersUserToggle(w http.ResponseWriter, r *http.Request) {
	body, _ := decodeJSONBody(r)
	uid := appInt(body, "id")
	enabled := app.BoolToIntVal(body["enabled"])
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
}

// adminUsersUserResetPass user_reset_pass 路由分支（从 adminUsers 拆出）
func (s *Server) adminUsersUserResetPass(w http.ResponseWriter, r *http.Request) {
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
	// 改密后必须让该用户**所有**旧会话失效（2026-12-07 审查修复）。
	//
	// 详细决策记录已移入知识库与提交说明。
	revoked := s.sess.delByUID(uid, "user", "")
	// 2026-12-19 审查修复：重置密码同步撤销已签发访问令牌
	s.App.RevokeUserAuthTokens(uid)
	log.Printf("user_reset_pass admin_ip=%s user_id=%d revoked_sessions=%d", clientIP(r), uid, revoked)
	apiOK(w, map[string]any{"revoked_sessions": revoked})
}

// adminUsersUserSources user_sources 路由分支（从 adminUsers 拆出）
func (s *Server) adminUsersUserSources(w http.ResponseWriter, r *http.Request) {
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
		// 管理端查看该用户自有源：账号凭据与密钥仅下发脱敏掩码；
		// 需要原文修改时在管理端 API 源编辑弹窗内单独获取。
		keyRows, _ := s.App.DB.Query(
			"SELECT note, key_value, enabled FROM source_keys WHERE source_id = ? ORDER BY id ASC",
			appInt(row, "id"))
		keys := make([]map[string]any, 0, len(keyRows))
		for _, kr := range keyRows {
			keys = append(keys, map[string]any{
				"note":      strOf(kr, "note"),
				"key_value": app.ContribKeyMask(s.App.KeyDecrypt(strOf(kr, "key_value"))),
				"enabled":   appInt(kr, "enabled"),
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

// ---- 合并自 adminusers_part3.go ----

// 本文件由 adminusers.go 按职责拆分而来（原文件超 200 行硬上限）。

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
