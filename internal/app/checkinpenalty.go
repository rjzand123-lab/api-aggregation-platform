// 签到失败惩罚：伪造一次翻倍禁用（1/2/4/8… 天），超过 100 年按永久；
// 每次失败、成功清零、管理员解除都落一行事件作为证据。状态取该用户最新一行事件。
package app

import (
	"log"
	"time"
)

const (
	checkinPenaltyKindFail    = "fail"
	checkinPenaltyKindLift    = "lift"
	checkinPenaltyKindSuccess = "success"
	// checkinPenaltyMaxDays 翻倍超过该天数按永久处理（100 年）。
	checkinPenaltyMaxDays = 36500
)

// CheckinPenaltyState 当前惩罚状态
type CheckinPenaltyState struct {
	Blocked    bool   `json:"blocked"`
	Permanent  bool   `json:"permanent"`
	BlockUntil string `json:"block_until"`
	FailCount  int    `json:"fail_count"`
}

// CheckinPenaltyOf 读取用户当前惩罚状态（取最新一条事件）。
func (a *App) CheckinPenaltyOf(userID int) CheckinPenaltyState {
	var st CheckinPenaltyState
	if a == nil || a.DB == nil || userID <= 0 {
		return st
	}
	row, err := a.DB.QueryRow(
		"SELECT kind, fail_count, block_until, permanent FROM checkin_penalty_events WHERE user_id = ? ORDER BY id DESC LIMIT 1", userID)
	if err != nil || row == nil {
		return st
	}
	if strOf(row, "kind") != checkinPenaltyKindFail {
		return st
	}
	st.FailCount = intOf(row, "fail_count")
	st.Permanent = intOf(row, "permanent") == 1
	st.BlockUntil = strOf(row, "block_until")
	if st.Permanent {
		st.Blocked = true
		return st
	}
	if t, perr := time.ParseInLocation("2006-01-02 15:04:05", st.BlockUntil, a.locOrUTC()); perr == nil && t.After(a.Now()) {
		st.Blocked = true
	}
	return st
}

// checkinPenaltyDays 第 n 次失败禁用天数：2^(n-1)，超过 100 年按永久。
func checkinPenaltyDays(failCount int) (int, bool) {
	days := 1
	for i := 1; i < failCount; i++ {
		if days > checkinPenaltyMaxDays/2 {
			return 0, true
		}
		days *= 2
	}
	if days > checkinPenaltyMaxDays {
		return 0, true
	}
	return days, false
}

// CheckinPenaltyRecordFail 记一次伪造失败并返回新的惩罚状态。
//
// 天数 = 2^(fail_count-1)，即第 1 次 1 天、第 2 次 2 天…；超过 100 年按永久。
func (a *App) CheckinPenaltyRecordFail(userID int, reason, ip, ua string) CheckinPenaltyState {
	var st CheckinPenaltyState
	if a == nil || a.DB == nil || userID <= 0 {
		return st
	}
	prev := a.CheckinPenaltyOf(userID)
	failCount := prev.FailCount + 1
	if failCount < 1 {
		failCount = 1
	}
	days, permanent := checkinPenaltyDays(failCount)
	now := a.Now()
	until := ""
	if !permanent {
		until = now.AddDate(0, 0, days).Format("2006-01-02 15:04:05")
	}
	var untilArg any
	if until != "" {
		untilArg = until
	}
	_, _, err := a.DB.Exec(
		"INSERT INTO checkin_penalty_events (user_id, kind, reason, fail_count, block_until, permanent, ip, ua, operator, created_at) VALUES (?,?,?,?,?,?,?,?,'',?)",
		userID, checkinPenaltyKindFail, TruncRunes(reason, 64), failCount, untilArg, BoolInt(permanent), TruncRunes(ip, 64), TruncRunes(ua, 255), now.Format("2006-01-02 15:04:05"))
	if err != nil {
		log.Printf("[checkin-penalty] 记录用户 %d 失败事件失败: %v", userID, err)
		return st
	}
	st = CheckinPenaltyState{Blocked: true, Permanent: permanent, BlockUntil: until, FailCount: failCount}
	return st
}

// CheckinPenaltyClearOnSuccess 签到成功后清零惩罚计数（落一行 success 事件）。
func (a *App) CheckinPenaltyClearOnSuccess(userID int) {
	if a == nil || a.DB == nil || userID <= 0 {
		return
	}
	prev := a.CheckinPenaltyOf(userID)
	if prev.FailCount == 0 && !prev.Blocked {
		return
	}
	_, _, err := a.DB.Exec(
		"INSERT INTO checkin_penalty_events (user_id, kind, fail_count, permanent, created_at) VALUES (?,?,0,0,?)",
		userID, checkinPenaltyKindSuccess, a.Now().Format("2006-01-02 15:04:05"))
	if err != nil {
		log.Printf("[checkin-penalty] 清零用户 %d 惩罚失败: %v", userID, err)
	}
}

// CheckinPenaltyList 管理端：最近惩罚事件（倒序）。
func (a *App) CheckinPenaltyList(limit int) []map[string]any {
	out := []map[string]any{}
	if a == nil || a.DB == nil {
		return out
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := a.DB.Query(
		`SELECT e.id, e.user_id, u.username, e.kind, e.reason, e.fail_count, e.block_until, e.permanent,
		        e.ip, e.ua, e.operator, e.created_at
		   FROM checkin_penalty_events e LEFT JOIN users u ON u.id = e.user_id
		  ORDER BY e.id DESC LIMIT ?`, limit)
	if err != nil {
		return out
	}
	for _, r := range rows {
		out = append(out, map[string]any{
			"id":          intOf(r, "id"),
			"user_id":     intOf(r, "user_id"),
			"username":    strOf(r, "username"),
			"kind":        strOf(r, "kind"),
			"reason":      strOf(r, "reason"),
			"fail_count":  intOf(r, "fail_count"),
			"block_until": strOf(r, "block_until"),
			"permanent":   intOf(r, "permanent") == 1,
			"ip":          strOf(r, "ip"),
			"ua":          strOf(r, "ua"),
			"operator":    strOf(r, "operator"),
			"created_at":  strOf(r, "created_at"),
		})
	}
	return out
}

// CheckinPenaltyLift 管理员解除某用户的签到禁用（落一行 lift 事件）。
func (a *App) CheckinPenaltyLift(userID int, operator string) bool {
	if a == nil || a.DB == nil || userID <= 0 {
		return false
	}
	st := a.CheckinPenaltyOf(userID)
	if !st.Blocked {
		return false
	}
	_, _, err := a.DB.Exec(
		"INSERT INTO checkin_penalty_events (user_id, kind, fail_count, permanent, operator, created_at) VALUES (?,?,0,0,?,?)",
		userID, checkinPenaltyKindLift, TruncRunes(operator, 64), a.Now().Format("2006-01-02 15:04:05"))
	if err != nil {
		log.Printf("[checkin-penalty] 解除用户 %d 惩罚失败: %v", userID, err)
		return false
	}
	return true
}
