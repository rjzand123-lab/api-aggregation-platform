// 签到与卡密兑换。
//
// 对齐 PHP common/checkin.php + common/redeem.php：
//   - 签到防重靠 user_checkins 的 (user_id, check_date) 唯一约束兜底（并发也安全）
//   - 入账走 billing_apply，全额计入赠送额度（与后台赠送语义一致，扣费优先扣赠送）
//   - 卡密兑换用「条件 UPDATE ... WHERE status=0」抢占，靠 rowCount==1 保证幂等
package app

import (
	"math/rand"
	"strings"
)

// CheckinEnabled 签到是否开启
func (a *App) CheckinEnabled() bool {
	return a.SettingGet("checkin_enabled", "0") == "1"
}

// CheckinRange 签到金额区间 [min,max]（未配置 [0,0]，且保证 min<=max）
func (a *App) CheckinRange() (float64, float64) {
	min := parseFloatLoose(a.SettingGet("checkin_min", "0"))
	max := parseFloatLoose(a.SettingGet("checkin_max", "0"))
	if min > max {
		min, max = max, min
	}
	return min, max
}

// CheckinToday 今日是否已签到；已签到返回金额与 true
func (a *App) CheckinToday(userID int) (float64, bool) {
	row, err := a.DB.QueryRow(
		"SELECT amount FROM user_checkins WHERE user_id = ? AND check_date = CURDATE()", userID)
	if err != nil || row == nil {
		return 0, false
	}
	return floatOf(row, "amount"), true
}

// CheckinResult 签到结果
type CheckinResult struct {
	OK     bool
	Amount float64
	Reason string // disabled | done | invalid
}

// CheckinDo 执行签到
//
// 并发防重靠唯一键：插入冲突时按已签到处理。
func (a *App) CheckinDo(userID int) CheckinResult {
	if !a.CheckinEnabled() {
		return CheckinResult{Reason: "disabled"}
	}
	min, max := a.CheckinRange()
	if min <= 0 || max <= 0 {
		return CheckinResult{Reason: "invalid"}
	}
	// 区间内随机（保留 2 位小数）
	span := int(roundTo((max-min)*100, 0))
	var amount float64
	if span <= 0 {
		amount = roundTo(max, 2)
	} else {
		amount = roundTo(min+float64(rand.Intn(span+1))/100, 2)
	}
	if amount < min || amount > max {
		amount = max // 浮点边界兜底
	}

	// 先占位插入（唯一键防重）
	_, _, err := a.DB.Exec(
		"INSERT INTO user_checkins (user_id, check_date, amount, created_at) VALUES (?, CURDATE(), ?, NOW())",
		userID, amount)
	if err != nil {
		// 唯一键冲突 → 已签到
		return CheckinResult{Reason: "done"}
	}

	// 入账（全额计入赠送额度）
	// 审计快照必须在入账**之前**读，否则 before 会等于 after。
	before := a.SnapshotOf(userID)
	a.billingApply(userID, amount, "grant", "每日签到奖励", "system", billingMeta{
		GrantPart: amount,
	}, false)
	a.AuditWriteAfter(userID, AuditTypeCheckin, amount, before,
		"每日签到奖励", "system", "checkin", "")
	return CheckinResult{OK: true, Amount: amount}
}

// RedeemResult 卡密兑换结果
type RedeemResult struct {
	OK     bool
	Amount float64
	Code   string
	Reason string // bad_code | not_found | used | error
	// Err 仅在 Reason=error（系统错误）时有值：原始错误只进日志，
	// 绝不拼进响应，调用方据此走 serverErr 而不是「卡密无效」。
	Err error
}

// RedeemNormalize 卡密规范化（去空白、转大写）
func RedeemNormalize(code string) string {
	s := strings.TrimSpace(code)
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "\t", "")
	return strings.ToUpper(s)
}
