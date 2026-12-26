// 本文件由 userapi.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"net/http"
	"strings"
	"time"
)

// checkinPenaltyText 惩罚中的用户提示文案。
func checkinPenaltyText(pen app.CheckinPenaltyState) string {
	if pen.Permanent {
		return "签到请求异常，已被永久限制签到，如有疑问请联系管理员"
	}
	return "签到请求异常，已限制签到至 " + pen.BlockUntil + "，如有疑问请联系管理员"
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
		pen := s.App.CheckinPenaltyOf(uid)
		out := map[string]any{
			"enabled": s.App.CheckinEnabled(),
			"done":    done,
			"amount":  amt,
			"range":   []float64{min, max},
		}
		if pen.Blocked {
			out["penalty_blocked"] = true
			out["penalty_until"] = pen.BlockUntil
			out["penalty_permanent"] = pen.Permanent
		}
		if out["enabled"] == true && done == false && !pen.Blocked {
			ticket, key, ttl := s.checkinGuard.issue(uid)
			out["ticket"] = ticket
			out["sign_key"] = key
			out["ticket_ttl"] = ttl
		}
		apiOK(w, out)

	case "checkin":
		if r.Method != http.MethodPost {
			apiErr(w, "仅支持 POST", 405)
			return
		}
		if s.throttleLocked("checkin", clientIP(r)) {
			apiErr(w, "签到尝试过于频繁，请 15 分钟后再试", 429)
			return
		}
		if pen := s.App.CheckinPenaltyOf(uid); pen.Blocked {
			apiErr(w, checkinPenaltyText(pen), 403)
			return
		}
		body, err := decodeJSONBody(r)
		if err != nil {
			apiErr(w, "请求体必须是合法的 JSON", 400)
			return
		}
		if reason := s.checkinGuard.verify(uid, r, body); reason != "" {
			if CheckinGuardForged(reason) {
				pen := s.App.CheckinPenaltyRecordFail(uid, reason, clientIP(r), r.UserAgent())
				s.throttleFail("checkin", clientIP(r))
				apiErr(w, checkinPenaltyText(pen), 403)
				return
			}
			apiErr(w, checkinGuardFailText, 403)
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
		s.App.CheckinPenaltyClearOnSuccess(uid)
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
			// 系统错误（写库失败已回滚）不能当「卡密无效」：那样用户会以为
			// 卡密是假的，而管理员在后台也查不到任何异常。原始错误只进日志。
			if res.Reason == "error" {
				serverErr(w, r, "wallet_redeem", "兑换失败，请稍后重试", res.Err)
				return
			}
			apiErr(w, app.RedeemFailText(res.Reason), 400)
			return
		}
		s.throttleClear("redeem", clientIP(r))
		// 重新取余额
		u2, _ := s.App.UserByID(uid)
		granted := moneyOf(u2["granted_balance"])
		apiOK(w, map[string]any{
			"amount":    res.Amount,
			"granted":   granted,
			"topped_up": moneyOf(u2["balance"]) - granted,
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
		table := s.balanceLogsTable()
		amountCol, balCol := "amount", "balance_after"
		if table == "balance_logs_v2" {
			amountCol, balCol = "amount_u", "balance_after_u"
		}
		rowValue := func(row map[string]any, col string) float64 {
			if table == "balance_logs_v2" {
				return app.MicroYuanFloat(int64OfAny(row, col))
			}
			return moneyOf(row[col])
		}
		total := 0
		if row, err := s.App.DB.QueryRow(
			"SELECT COUNT(*) c FROM "+table+" WHERE user_id = ? AND DATE(created_at) = ?", uid, date); err == nil {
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
			`SELECT type, `+amountCol+` amt_col, `+balCol+` bal_col, grant_part, model, prompt_tokens,
			        completion_tokens, cached_tokens, remark, created_at
			 FROM `+table+` WHERE user_id = ? AND DATE(created_at) = ?
			 ORDER BY id DESC LIMIT ? OFFSET ?`, uid, date, per, offset)
		logs := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			logs = append(logs, map[string]any{
				// moneyOf 而非 floatOfAny：decimal 列以字符串返回，floatOfAny
				// 遇 '-' 直接跳过符号，会把扣费 -1.234567 显示成 +1.234567
				"type":              strOf(row, "type"),
				"amount":            rowValue(row, "amt_col"),
				"balance_after":     rowValue(row, "bal_col"),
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
