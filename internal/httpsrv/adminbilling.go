// 管理端计费路由：余额调整、余额流水、密钥额度。
//
// 从 admincore.go 拆出（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
)

// adminBilling 余额调整 / 流水 / 密钥封顶
func (s *Server) adminBilling(w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "balance_convert":
		s.adminBalanceConvert(w, r, sess)

	case "balance_adjust":
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		// 兼容两种字段名：前端弹窗传 uid，其它调用方/旧接口传 user_id。
		// （只读 user_id 时前端只发 uid，uid 恒为 0，调账一律「参数错误」。）
		uid := appInt(body, "user_id")
		if uid <= 0 {
			uid = appInt(body, "uid")
		}
		if uid <= 0 {
			apiErr(w, "参数错误：缺少用户 ID", 400)
			return
		}

		amount := moneyOf(body["amount"])
		if amount == 0 {
			apiErr(w, "参数错误：金额不能为 0", 400)
			return
		}
		if amount < 0 {
			amount = -amount // 统一按金额绝对值处理，方向由 action 决定
		}
		// 绝对值上限 100 万元：这是人工调账，不是批量入账，超出必然是手滑或脚本出错。
		if amount > 1000000 {
			apiErr(w, "调整金额不能超过 1000000 元", 400)
			return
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
			// 有效期夹到 0~3650：负数会被 grantbatch 解释成「永久」，
			// 超大天数只会写出无意义日期（与额度包 / 商品同一口径）。
			expireDays = appInt(body, "expire_days")
			if expireDays < 0 {
				expireDays = 0
			}
			if expireDays > 3650 {
				expireDays = 3650
			}
		case "reduce":
			delta = -amount
		default:
			apiErr(w, "参数错误：未知操作 "+action, 400)
			return
		}

		operator := sess.Name
		before := s.App.UserBalance(uid)
		// 入账失败必须让管理员看到失败：此前丢弃返回值，用户不存在/写库失败
		// 也回 ok:true，管理员以为调账成功。
		if err := s.App.BalanceAdjustPart(uid, delta, grantPart, expireDays, remark, operator); err != nil {
			logErr("balance_adjust", r, "调整余额失败", err)
			apiErr(w, "调整余额失败", 500)
			return
		}
		wal := s.App.BillingWallet(uid)
		apiOK(w, map[string]any{
			"granted_balance":   wal.Granted,
			"topped_up_balance": wal.ToppedUp,
			"changed":           wal.Balance - before,
			"action":            action,
		})

	case "balance_logs":
		page := app.MaxInt(1, app.AtoiSafe(r.URL.Query().Get("page")))
		limit := 50
		offset := (page - 1) * limit
		table := s.balanceLogsTable()
		amountCol, balCol := "l.amount", "l.balance_after"
		if table == "balance_logs_v2" {
			amountCol, balCol = "l.amount_u", "l.balance_after_u"
		}
		whereSQL := "1=1"
		args := []any{}
		if v := queryUserID(r); v > 0 {
			whereSQL += " AND l.user_id = ?"
			args = append(args, v)
		}
		total := 0
		if row, err := s.App.DB.QueryRow("SELECT COUNT(*) c FROM "+table+" l WHERE "+whereSQL, args...); err == nil {
			total = intOfAny(row, "c")
		}
		listArgs := append(append([]any{}, args...), limit, offset)
		rows, _ := s.App.DB.Query(
			`SELECT l.id, l.user_id, l.client_key_id, l.type, `+amountCol+` amount_col, `+balCol+` bal_col,
			        l.grant_part, l.model, l.source_id, l.prompt_tokens, l.completion_tokens,
			        l.cached_tokens, l.remark, l.operator, l.created_at, u.username
			 FROM `+table+` l LEFT JOIN users u ON u.id = l.user_id
			 WHERE `+whereSQL+` ORDER BY l.id DESC LIMIT ? OFFSET ?`, listArgs...)
		list := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			amount, balAfter := moneyOf(row["amount_col"]), moneyOf(row["bal_col"])
			if table == "balance_logs_v2" {
				amount = app.MicroYuanFloat(int64OfAny(row, "amount_col"))
				balAfter = app.MicroYuanFloat(int64OfAny(row, "bal_col"))
			}
			list = append(list, map[string]any{
				"id":                appInt(row, "id"),
				"user_id":           appInt(row, "user_id"),
				"username":          strOf(row, "username"),
				"client_key_id":     app.IntPtrOf(row, "client_key_id"),
				"type":              strOf(row, "type"),
				"amount":            amount,
				"balance_after":     balAfter,
				"grant_part":        moneyOf(row["grant_part"]),
				"model":             strOf(row, "model"),
				"source_id":         app.IntPtrOf(row, "source_id"),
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
