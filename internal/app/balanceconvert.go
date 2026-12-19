// 赠送额 ↔ 充值额 互转（管理员操作，2026-11-27 新增）
// 详细决策记录已移入知识库与提交说明。

package app

import (
	"aiapigo/internal/mydb"
	"errors"
	"time"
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
	Amount      float64 // 实际转换金额
	Direction   string  // 方向
	Balance     float64 // 转换后总余额（不变）
	Granted     float64 // 转换后赠送余额
	ToppedUp    float64 // 转换后充值余额
	ExpireDays  int     // 充值转赠送时写入的有效期天数
	GrantBefore float64 // 转换前赠送余额
	TopupBefore float64 // 转换前充值余额
}

// BalanceConvert 赠送额 ↔ 充值额 互转
// 详细决策记录已移入知识库与提交说明。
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

// ---- 合并自 balanceconvert_part2.go ----

// 本文件由 balanceconvert.go 按职责拆分而来（原文件超 200 行硬上限）。
//
// 职责：事务内按 FIFO 扣减未过期赠送批次。
// 与 internal/app/grantbatch_part2.go 的 GrantBatchesConsume 是同一口径的两份实现，
// 差别只在连接来源：那个走 a.DB（另开连接），事务内不能用，故此处收 tx。

// convertConsumeBatches 事务内按 FIFO 扣减未过期批次，返回实际扣到的金额
//
// 与 GrantBatchesConsume 的区别：那个走 a.DB（另开连接），事务内不能用，
// 因此这里内联同一口径（先到期先扣、跳过已过期与零剩余）。
func (a *App) convertConsumeBatches(tx *mydb.Tx, userID int, want float64) float64 {
	// FOR UPDATE：转换是「先读 remain 再扣」，同一个用户并发转换时两个事务会读到
	// 同一个 remain 各扣一次，把批次扣穿（欠账）。行锁让第二个事务排队、重读到新值。
	rows, err := tx.Query(
		`SELECT id, remain, expire_at FROM user_grant_batches
		 WHERE user_id = ? AND remain > 0
		 ORDER BY (expire_at IS NULL) ASC, expire_at ASC, id ASC FOR UPDATE`, userID)
	if err != nil {
		return 0
	}
	now := a.Now()
	left := roundTo(want, 6)
	done := 0.0
	for _, r := range rows {
		if left <= 0 {
			break
		}
		remain := roundTo(floatOf(r, "remain"), 6)
		if remain <= 0 {
			continue
		}
		// 已过期批次不参与（由 expireGrantBatchesInto 清零）
		if exp := strOf(r, "expire_at"); exp != "" {
			if t, perr := time.ParseInLocation("2006-01-02 15:04:05", exp, a.locOrUTC()); perr == nil && !t.After(now) {
				continue
			}
		}
		take := remain
		if take > left {
			take = left
		}
		// 条件更新 + 影响行数判定：拿不到行说明这批已被别处扣掉/清零，
		// 本次不计入已扣金额（宁可少转，不可凭空多转）。
		affected, _, uerr := tx.Exec(
			"UPDATE user_grant_batches SET remain = remain - ? WHERE id = ? AND remain >= ?",
			take, intOf(r, "id"), take)
		if uerr != nil || affected != 1 {
			continue
		}
		left = roundTo(left-take, 6)
		done = roundTo(done+take, 6)
	}
	return done
}
