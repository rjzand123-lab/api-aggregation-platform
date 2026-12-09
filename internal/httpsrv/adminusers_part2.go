// 本文件由 adminusers.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"aiapigo/internal/mydb"
	"log"
	"net/http"
	"strings"
)

// adminUsersUserBatch user_batch 路由分支（从 adminUsers 拆出）
func (s *Server) adminUsersUserBatch(w http.ResponseWriter, r *http.Request) {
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
			//
			// 全部放在**一个事务**里：任一步失败整体回滚，不留「用户删了、
			// 密钥还在」的孤儿行——残留密钥仍然能通过鉴权，那才是最危险的。
			// redeem_codes.used_by 置 NULL 而不是删卡密：卡密是收过钱的凭证，
			// 账要永久留着，只解除与已删用户的关联。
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
	// 改前这里只改库里的哈希：会话是按随机 id 存在内存 map 里的，改密后
	// 受害者已经登录的 Cookie 仍然有效——账号被盗时「管理员重置密码」
	// 赶不走攻击者，等于没做处置。与 admin_pass_change 同一套做法
	// （sessionStore.delByUID），差别只在用户端不保留当前会话：这次操作是
	// 管理员在后台发起的，被重置者本来就不该继续在线。
	revoked := s.sess.delByUID(uid, "user", "")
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
