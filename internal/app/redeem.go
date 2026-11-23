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
	"time"

	"aiapigo/internal/mydb"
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
	a.billingApply(userID, amount, "grant", "每日签到奖励", "system", billingMeta{
		GrantPart: amount,
	})
	return CheckinResult{OK: true, Amount: amount}
}

// RedeemResult 卡密兑换结果
type RedeemResult struct {
	OK     bool
	Amount float64
	Code   string
	Reason string // bad_code | not_found | used
}

// RedeemNormalize 卡密规范化（去空白、转大写）
func RedeemNormalize(code string) string {
	s := strings.TrimSpace(code)
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "\t", "")
	return strings.ToUpper(s)
}

// RedeemTry 尝试兑换
func (a *App) RedeemTry(code string, userID int, ip string) RedeemResult {
	want := RedeemNormalize(code)
	if want == "" || len(want) > 32 {
		return RedeemResult{Reason: "bad_code"}
	}

	var res RedeemResult
	err := a.DB.Tx(func(tx *mydb.Tx) error {
		// 条件 UPDATE 抢占：只有 status=0 才能成功，靠 rowCount==1 保证幂等
		affected, _, err := tx.Exec(
			"UPDATE redeem_codes SET status = 1, used_by = ?, used_at = NOW(), used_ip = ? WHERE code = ? AND status = 0",
			userID, ip, want)
		if err != nil {
			return err
		}
		if affected != 1 {
			// 区分「不存在」与「已使用」
			row, qerr := tx.QueryRow("SELECT status FROM redeem_codes WHERE code = ?", want)
			if qerr != nil || row == nil {
				res.Reason = "not_found"
			} else {
				res.Reason = "used"
			}
			return errAbort
		}
		row, qerr := tx.QueryRow(
			"SELECT amount, kind, grant_expire_days FROM redeem_codes WHERE code = ?", want)
		if qerr != nil || row == nil {
			return errAbort
		}
		amount := roundTo(floatOf(row, "amount"), 6)
		// kind=1 全额计入赠送额度；kind=0 全额计入充值额度
		grantPart := 0.0
		expireDays := 0
		if intOf(row, "kind") == 1 {
			grantPart = amount
			expireDays = intOf(row, "grant_expire_days")
		}

		// 事务内入账：直接复用 billingApply 会另开连接，故这里内联同样的写库逻辑
		urow, uerr := tx.QueryRow(
			"SELECT balance, granted_balance, granted_expire_at FROM users WHERE id = ?", userID)
		if uerr != nil || urow == nil {
			return errAbort
		}
		grantDelta := grantPart
		tx.Exec(
			"UPDATE users SET granted_balance = GREATEST(0, granted_balance + ?), balance = GREATEST(0, balance + ?) WHERE id = ?",
			grantDelta, amount, userID)
		balanceAfter := roundTo(maxFloat(0, floatOf(urow, "balance")+amount), 6)
		tx.Exec(
			`INSERT INTO balance_logs
				(user_id, type, amount, balance_after, grant_part, remark, operator)
			 VALUES (?,?,?,?,?,?,?)`,
			userID, "redeem", amount, balanceAfter, absFloat(grantDelta), "卡密兑换 "+want, "redeem")

		// 赠送部分按批次记账（事务内直接写，避免另开连接）：
		// 每张卡各自按自己的 grant_expire_days 到期，互不覆盖。
		if grantDelta > 0 {
			var expire any
			if expireDays > 0 {
				expire = time.Now().In(a.loc).AddDate(0, 0, expireDays).Format("2006-01-02 15:04:05")
			}
			tx.Exec(
				`INSERT INTO user_grant_batches (user_id, amount, remain, source, remark, created_at, expire_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?)`,
				userID, grantDelta, grantDelta, GrantBatchSourceRedeem, "卡密兑换 "+want,
				time.Now().In(a.loc).Format("2006-01-02 15:04:05"), expire)
			// 单一过期时间字段同步成「未过期批次里最晚的」（用户端展示用）
			if expire != nil {
				tx.Exec(
					`UPDATE users SET granted_expire_at =
					   CASE WHEN granted_expire_at IS NULL OR granted_expire_at < ? THEN ? ELSE granted_expire_at END
					 WHERE id = ?`, expire, expire, userID)
			} else {
				tx.Exec("UPDATE users SET granted_expire_at = NULL WHERE id = ?", userID)
			}
		}

		res = RedeemResult{OK: true, Amount: amount, Code: want}
		return nil
	})
	if err != nil && err != errAbort {
		return RedeemResult{Reason: "error"}
	}
	return res
}

// errAbort 事务主动回滚信号
var errAbort = errAbortType{}

type errAbortType struct{}

func (errAbortType) Error() string { return "app: abort transaction" }

// RedeemFailText 兑换失败文案
func RedeemFailText(reason string) string {
	switch reason {
	case "bad_code":
		return "卡密格式不正确"
	case "not_found":
		return "卡密不存在"
	case "used":
		return "该卡密已被使用"
	default:
		return "兑换失败，请稍后重试"
	}
}

var _ = time.Now
