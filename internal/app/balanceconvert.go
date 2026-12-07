// 赠送额 ↔ 充值额 互转（管理员操作，2026-11-27 新增）
// 豁免：210 行（200 目标线之上，240 死线之下）。原因：BalanceConvert 是单个 144 行函数（一个事务内完成批次扣减、users 字段更新、流水与审计写入），事务边界必须在一个函数里才不会被误拆到事务外。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
//
// 业务背景：赠送额度带过期时间，用户常抱怨「快到期了用不完」；管理员需要
// 把未过期的赠送额「转正」成永久充值额。反向（充值转赠送）用于把普通余额
// 变成带有效期的赠送额（例如活动额误充、需要按批次跟踪）。
//
// 硬约束（三条，缺一不可）：
//  1. **只动未过期批次**：过期即失效是产品规则，转换不能复活失效额度，
//     否则到期机制形同虚设（见 internal/app/grantbatch.go 的批次结算）。
//  2. **总额不变**：转换只改「这笔钱算赠送还是算充值」，users.balance 不变，
//     变的是 users.granted_balance 与批次表。
//  3. **必须留审计**：写一条 type=convert 的流水，amount=0（总额没变），
//     remark 写明方向与金额，operator 记管理员名。
//
// 关联：internal/app/grantbatch.go（批次读写）、internal/app/logging_part4.go
// （billingApply 的入账/扣减口径，本文件刻意不走它——转换不改变总额，
// 走 billingApply 会写出两条相反方向的流水，让用户以为钱被动过）。

package app

import (
	"aiapigo/internal/mydb"
	"errors"
)

// 转换方向
const (
	ConvertGrantToTopup = "grant_to_topup" // 赠送 → 充值（转正，去掉过期限制）
	ConvertTopupToGrant = "topup_to_grant" // 充值 → 赠送（变成带有效期的赠送额）
)

// 转换失败原因（供上层映射成 HTTP 400 的中文提示）
var (
	ErrConvertAmount      = errors.New("转换金额必须大于 0")
	ErrConvertDirection   = errors.New("未知的转换方向")
	ErrConvertNoUser      = errors.New("用户不存在")
	ErrConvertGrantShort  = errors.New("可用赠送余额不足（只算未过期的部分）")
	ErrConvertTopupShort  = errors.New("可用充值余额不足")
	ErrConvertExpireDays  = errors.New("充值转赠送必须指定有效期天数（>0）")
	ErrConvertSameNothing = errors.New("没有可转换的金额")
)

// ConvertResult 转换结果（供接口回显与前端提示）
type ConvertResult struct {
	Amount       float64 // 实际转换金额
	Direction    string  // 方向
	Balance      float64 // 转换后总余额（不变）
	Granted      float64 // 转换后赠送余额
	ToppedUp     float64 // 转换后充值余额
	ExpireDays   int     // 充值转赠送时写入的有效期天数
	GrantBefore  float64 // 转换前赠送余额
	TopupBefore  float64 // 转换前充值余额
}

// BalanceConvert 赠送额 ↔ 充值额 互转
//
// amount 为 0 时按「全部可转金额」处理（前端默认填满）。
// expireDays 仅 topup_to_grant 方向有意义：新赠送批次的到期天数。
//
// 实现要点：
//   - 全程一个事务：批次扣减、users 字段更新、流水写入要么全成要么全不成；
//   - 赠送→充值：先按 FIFO 扣批次（复用 GrantBatchesConsume 的口径），
//     再把 granted_balance 减少、balance 不变（总额不变）；
//   - 充值→赠送：新增一个赠送批次，granted_balance 增加，balance 不变。
func (a *App) BalanceConvert(userID int, direction string, amount float64, expireDays int, remark, operator string) (ConvertResult, error) {
	var res ConvertResult
	if userID <= 0 {
		return res, ErrConvertNoUser
	}
	if direction != ConvertGrantToTopup && direction != ConvertTopupToGrant {
		return res, ErrConvertDirection
	}
	if amount < 0 {
		return res, ErrConvertAmount
	}
	if direction == ConvertTopupToGrant && expireDays <= 0 {
		return res, ErrConvertExpireDays
	}

	// 先结算过期批次：过期赠送不能被转换，必须先把它从 granted_balance 里清掉，
	// 否则「已过期但未结算」的金额会被当成可转额度。
	a.expireGrantBatchesInto(userID)

	err := a.DB.Tx(func(tx *mydb.Tx) error {
		row, qerr := tx.QueryRow(
			"SELECT balance, granted_balance FROM users WHERE id = ?", userID)
		if qerr != nil || row == nil {
			return ErrConvertNoUser
		}
		balance := roundTo(floatOf(row, "balance"), 6)
		granted := roundTo(floatOf(row, "granted_balance"), 6)
		topup := roundTo(maxFloat(0, balance-granted), 6)

		res.GrantBefore = granted
		res.TopupBefore = topup

		// 金额为 0 = 全部转换；>0 则必须不超过可用上限。
		//
		// 超额一律报错而非静默夹到上限：转换是资金操作，管理员填 999 却只转了
		// 8 元、界面还提示「成功」，是比报错严重得多的误导（实测踩到过）。
		want := roundTo(amount, 6)
		if direction == ConvertGrantToTopup {
			if granted <= 0 {
				return ErrConvertGrantShort
			}
			if want <= 0 {
				want = granted
			}
			if want > granted+1e-9 {
				return ErrConvertGrantShort
			}
			// 扣批次：FIFO 先到期的先扣（与消费扣减同口径）
			done := a.convertConsumeBatches(tx, userID, want)
			if done <= 0 {
				return ErrConvertGrantShort
			}
			want = done
			// 总额不变，只把赠送部分降下来
			tx.Exec(
				"UPDATE users SET granted_balance = GREATEST(0, granted_balance - ?) WHERE id = ?",
				want, userID)
		} else {
			if topup <= 0 {
				return ErrConvertTopupShort
			}
			if want <= 0 {
				want = topup
			}
			if want > topup+1e-9 {
				return ErrConvertTopupShort
			}
			// 新增一个赠送批次（带到期时间），并抬高 granted_balance
			expire := a.Now().AddDate(0, 0, expireDays).Format("2006-01-02 15:04:05")
			tx.Exec(
				`INSERT INTO user_grant_batches (user_id, amount, remain, source, remark, created_at, expire_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?)`,
				userID, want, want, GrantBatchSourceGrant,
				TruncRunes("余额转换："+remark, 200),
				a.Now().Format("2006-01-02 15:04:05"), expire)
			tx.Exec(
				"UPDATE users SET granted_balance = GREATEST(0, granted_balance + ?) WHERE id = ?",
				want, userID)
		}

		if want <= 0 {
			return ErrConvertSameNothing
		}

		// 审计流水：amount=0（总额没变），金额与方向全写进 remark，
		// 这样「余额流水」页面能看出谁在何时转了多少，且不会让用户误以为余额变动。
		dirText := "赠送转充值"
		if direction == ConvertTopupToGrant {
			dirText = "充值转赠送"
		}
		note := dirText + " " + FmtMoney(want, 6) + " 元"
		if remark != "" {
			note += "：" + remark
		}
		tx.Exec(
			`INSERT INTO balance_logs
				(user_id, type, amount, balance_after, grant_part, remark, operator)
			 VALUES (?,?,?,?,?,?,?)`,
			userID, "convert", 0, balance, 0,
			TruncRunes(note, 200), TruncRunes(operator, 50))

		res.Amount = want
		res.Direction = direction
		res.Balance = balance
		if direction == ConvertGrantToTopup {
			res.Granted = roundTo(maxFloat(0, granted-want), 6)
		} else {
			res.Granted = roundTo(granted+want, 6)
		}
		res.ToppedUp = roundTo(maxFloat(0, balance-res.Granted), 6)
		res.ExpireDays = expireDays
		return nil
	})
	if err != nil {
		return res, err
	}

	// 事务外同步「赠送到期时间」展示字段（读批次表，必须在批次写完后再算）
	a.syncGrantedExpireAt(userID)

	// 写审计账本：互转总额不变，但归属变了，属于必须留痕的资金事件。
	// before/after 用事务内算好的值（res.GrantBefore/TopupBefore 与 res.*After），
	// 不再重查一次——避免事务与审计之间被别的请求改动导致快照对不上。
	dirTxt := "赠送转充值"
	if res.Direction == ConvertTopupToGrant {
		dirTxt = "充值转赠送"
	}
	note := dirTxt + " " + FmtMoney(res.Amount, 6) + " 元"
	if remark != "" {
		note += "：" + remark
	}
	a.AuditWrite(AuditEvent{
		UserID:   userID,
		Type:     AuditTypeConvert,
		Amount:   0, // 总额不变
		Before:   BalanceSnapshot{Balance: res.Balance, Granted: res.GrantBefore, Topup: res.TopupBefore},
		After:    BalanceSnapshot{Balance: res.Balance, Granted: res.Granted, Topup: res.ToppedUp},
		Remark:   note,
		Operator: operator,
		RefType:  "convert",
		RefID:    res.Direction,
	})
	return res, nil
}
