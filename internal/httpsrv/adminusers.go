// 管理端用户路由：dispatcher + 用户列表查询（读）。
//
// 从 admincore.go 拆出（原文件超 200 行硬上限）；2026-12-07 再次拆分：
// 用户写操作（建号/改档/开反代渠道）移至 adminusers_write.go——原文件已到 240 行死线。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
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
