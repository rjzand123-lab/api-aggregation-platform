// 赠送到期的扣减原语与「无批次历史数据」的结算入口（2026-12-07）。
// 批次口径（哪些过期、汇总金额）在别处；本文件只管金额怎么落到 users 两列
// 与流水怎么写——两条入口共用这一份实现，不会各写一遍再漂移。
package app

import (
	"errors"
	"log"

	"aiapigo/internal/mydb"
)

// settleLegacyGrantedExpiry 没有批次的历史数据：按 users.granted_expire_at 判过期，
// 把赠送额从余额里真扣掉（旧实现只 SET granted_balance = 0，等于转成永久余额）。
// 幂等由 WHERE granted_balance > 0 把住：重复执行影响 0 行。
func (a *App) settleLegacyGrantedExpiry(userID int) float64 {
	if userID <= 0 || a.DB == nil {
		return 0
	}
	// 只在「一条批次都没有」时接管：有批次的用户由 expireGrantBatchesInto 按批次
	// 结算（口径精确到每一份）。若这里也动手，「剩下的 granted_balance」会被整份
	// 抹掉并同时扣余额 —— 在 granted_balance 与批次之和存在 drift 时会多扣用户的钱。
	// 旧实现在这条分支上无条件 `SET granted_balance = 0`，等于把一个数据异常
	// 悄悄变成了用户的损失。
	if len(a.GrantBatches(userID)) > 0 {
		return 0
	}
	before := a.SnapshotOf(userID)
	burned := 0.0
	err := a.DB.Tx(func(tx *mydb.Tx) error {
		row, err := tx.QueryRow(
			"SELECT granted_balance FROM users WHERE id = ? AND granted_balance > 0", userID)
		if err != nil {
			if errors.Is(err, mydb.ErrNoRows) {
				return nil // 没有可结算的赠送（并发已结算/本来就没有）：不是错误
			}
			return err
		}
		amount := roundTo(floatOf(row, "granted_balance"), 6)
		if amount <= 0 {
			return nil
		}
		got, err := deductGrantedExpiryInTx(tx, userID, amount, true)
		if err != nil {
			return err
		}
		burned = got
		return nil
	})
	if err != nil {
		log.Printf("[billing] 历史赠送到期结算失败 user=%d: %v（未扣余额，下次读钱包会重试）", userID, err)
		return 0
	}
	if burned <= 0 {
		return 0
	}
	// 把 users.granted_expire_at 收敛掉（没有批次时会写 NULL）：否则这个过去时间
	// 会让每次读钱包都再进来一次，白开一次事务。
	a.syncGrantedExpireAt(userID)
	a.AuditWrite(AuditEvent{
		UserID: userID, Type: AuditTypeGrantExp, Amount: -burned,
		Before: before, After: a.SnapshotOf(userID),
		Remark:   "赠送到期（历史无批次）：" + FmtMoney(burned, 6) + " 元未使用额度失效（已从余额扣减）",
		Operator: "system", RefType: "grant_batch",
	})
	return burned
}

// deductGrantedExpiryInTx 事务内把到期赠送额从余额里扣掉，并写一条赠送到期流水。
// guard 为 true 时追加 WHERE granted_balance > 0，作为「只执行一次」的闸门。
// balance 一列**不夹 0**：到期回收要如实扣减，欠款账户因此更负正是想要的语义
// （此前 GREATEST(0, balance - ?) 会把欠款抹平成 0，等于凭空送钱）。
func deductGrantedExpiryInTx(tx *mydb.Tx, userID int, amount float64, guard bool) (float64, error) {
	if amount <= 0 {
		return 0, nil
	}
	stmt := "UPDATE users SET granted_balance = GREATEST(0, granted_balance - ?), " +
		"balance = balance - ? WHERE id = ?"
	args := []any{roundTo(amount, 6), roundTo(amount, 6), userID}
	if guard {
		stmt += " AND granted_balance > 0"
	}
	affected, _, err := tx.Exec(stmt, args...)
	if err != nil {
		return 0, err
	}
	if affected == 0 {
		return 0, nil
	}
	row, err := tx.QueryRow("SELECT balance FROM users WHERE id = ?", userID)
	if err != nil {
		return 0, err
	}
	if row == nil {
		return 0, errUserNotFound
	}
	if _, _, err := tx.Exec(
		"INSERT INTO balance_logs (user_id, type, amount, balance_after, grant_part, remark, operator) "+
			"VALUES (?,?,?,?,?,?,?)",
		userID, AuditTypeGrantExp, -roundTo(amount, 6), roundTo(floatOf(row, "balance"), 6),
		roundTo(amount, 6),
		TruncRunes("赠送到期："+FmtMoney(amount, 6)+" 元未使用额度失效（已从余额扣减）", 200),
		"system"); err != nil {
		return 0, err
	}
	return roundTo(amount, 6), nil
}
