// 本文件由 redeem.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"aiapigo/internal/mydb"
	"time"
)

// RedeemTry 尝试兑换
func (a *App) RedeemTry(code string, userID int, ip string) RedeemResult {
	want := RedeemNormalize(code)
	if want == "" || len(want) > 32 {
		return RedeemResult{Reason: "bad_code"}
	}

	var res RedeemResult
	// 事务内取到的「兑换前」快照，事务提交成功后再写审计账本
	var beforeSnap BalanceSnapshot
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
			// 卡密刚被抢占却读不到面额 = 系统异常，不能当「卡密无效」回给用户
			res.Reason = "error"
			res.Err = qerr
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
			res.Reason = "error"
			res.Err = uerr
			return errAbort
		}
		// 变动前快照：直接用事务内已读到的 urow（不再查一次，保证与入账同一时刻）
		beforeSnap = BalanceSnapshot{
			Balance: roundTo(floatOf(urow, "balance"), 6),
			Granted: roundTo(floatOf(urow, "granted_balance"), 6),
		}
		beforeSnap.Topup = roundTo(maxFloat(0, beforeSnap.Balance-beforeSnap.Granted), 6)

		// 入账语句：error 必须逐条检查并回滚。
		// 丢弃 error 的后果是「卡密标成已用、余额没加上」——事务照常提交，
		// 用户钱货两空且没有任何日志，事后无法定位。
		grantDelta := grantPart
		if _, _, uerr := tx.Exec(
			"UPDATE users SET granted_balance = GREATEST(0, granted_balance + ?), balance = GREATEST(0, balance + ?) WHERE id = ?",
			grantDelta, amount, userID); uerr != nil {
			return uerr
		}
		balanceAfter := roundTo(maxFloat(0, floatOf(urow, "balance")+amount), 6)
		if _, _, lerr := tx.Exec(
			`INSERT INTO balance_logs
				(user_id, type, amount, balance_after, grant_part, remark, operator)
			 VALUES (?,?,?,?,?,?,?)`,
			userID, "redeem", amount, balanceAfter, absFloat(grantDelta), "卡密兑换 "+want, "redeem"); lerr != nil {
			return lerr
		}

		// 赠送部分按批次记账（事务内直接写，避免另开连接）：
		// 每张卡各自按自己的 grant_expire_days 到期，互不覆盖。
		if grantDelta > 0 {
			var expire any
			if expireDays > 0 {
				expire = time.Now().In(a.locOrUTC()).AddDate(0, 0, expireDays).Format("2006-01-02 15:04:05")
			}
			if _, _, berr := tx.Exec(
				`INSERT INTO user_grant_batches (user_id, amount, remain, source, remark, created_at, expire_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?)`,
				userID, grantDelta, grantDelta, GrantBatchSourceRedeem, "卡密兑换 "+want,
				time.Now().In(a.locOrUTC()).Format("2006-01-02 15:04:05"), expire); berr != nil {
				return berr
			}
			// 单一过期时间字段同步成「未过期批次里最晚的」（用户端展示用）
			if expire != nil {
				if _, _, eerr := tx.Exec(
					`UPDATE users SET granted_expire_at =
					   CASE WHEN granted_expire_at IS NULL OR granted_expire_at < ? THEN ? ELSE granted_expire_at END
					 WHERE id = ?`, expire, expire, userID); eerr != nil {
					return eerr
				}
			} else if _, _, eerr := tx.Exec(
				"UPDATE users SET granted_expire_at = NULL WHERE id = ?", userID); eerr != nil {
				return eerr
			}
		}

		res = RedeemResult{OK: true, Amount: amount, Code: want}
		return nil
	})
	if err != nil && err != errAbort {
		// 事务内任一写库语句失败 → Tx 已 ROLLBACK，卡密状态与余额都回到原样。
		// 带上原始 err 供上层记日志；对外只说「系统错误」。
		return RedeemResult{Reason: "error", Err: err}
	}
	// 兑换成功才写审计（事务已提交，此时读到的 after 才是最终值）。
	// 卡密号记进 ref_id：卡密表可被管理员删除，但账本永久留存，事后仍能搜到。
	if res.OK {
		a.AuditWriteAfter(userID, AuditTypeRedeem, res.Amount, beforeSnap,
			"卡密兑换 "+res.Code, "redeem", "redeem_code", res.Code)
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
