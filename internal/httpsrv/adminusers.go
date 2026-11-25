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
	case "user_batch":
		s.adminUsersUserBatch(w, r)
	case "user_toggle":
		s.adminUsersUserToggle(w, r)
	case "user_reset_pass":
		s.adminUsersUserResetPass(w, r)
	case "user_sources":
		s.adminUsersUserSources(w, r)
	}
}

// adminUsersUsers users 路由分支（从 adminUsers 拆出）
func (s *Server) adminUsersUsers(w http.ResponseWriter, r *http.Request) {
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
			"key_n":    keyCount,
			"source_n": srcCount,
			"keys":     keyCount, // 保留旧键名，外部脚本可能还在读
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
	level := appInt(body, "level")
	_, lastID, err := s.App.DB.Exec(
		"INSERT INTO users (username, pass_hash, level, enabled) VALUES (?,?,?,1)",
		username, hash, level)
	if err != nil {
		apiErr(w, "创建失败", 500)
		return
	}
	apiOK(w, map[string]any{"id": lastID})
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
}
