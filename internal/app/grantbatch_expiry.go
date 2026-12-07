// 赠送到期的扣减原语与「无批次历史数据」的结算入口（2026-12-07）。
//
// 从 grantbatch_part3.go 拆出：那边加完「到期真扣余额」的说明后 223 行，
// 超过 200 行目标线。拆分依据是职责——
//
//	grantbatch_part3.go   批次口径：哪些批次过期了、清零、汇总金额
//	本文件                扣减口径：金额怎么落到 users 两列上、流水怎么写
//
// 后者是两条入口（批次口径 / 历史单字段口径）共用的**唯一**实现，
// 这样「到期怎么扣钱」只有一份代码，不会两条路径各写一遍再漂移。
package app

import (
	"errors"
	"log"

	"aiapigo/internal/mydb"
)

// settleLegacyGrantedExpiry 没有批次记录的历史数据：按 users.granted_expire_at
// 判定过期，并把赠送额从余额里真扣掉（返回实扣金额）
//
// ## 为什么还需要它
//
// 正常路径每笔赠送都有批次（GrantBatchAdd / 兑换 / 签到），但迁移失败、
// 或早期直接 UPDATE 过余额的用户没有批次，只剩单一过期时间字段。
// 旧实现在 balance.go 里对这类数据只做 SET granted_balance = 0，
// 同样把赠送额变成了永久余额——与 #1 是同一个洞，只是入口不同。
//
// ## 幂等
//
// 判定与扣减都由 WHERE granted_balance > 0 把住：第一次执行把赠送清零、
// 余额减掉；重复执行时该行不再匹配，影响行数为 0，一分不动。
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

// deductGrantedExpiryInTx 事务内把到期赠送额从余额里扣掉，并写一条赠送到期流水
//
// guard 为 true 时追加 WHERE granted_balance > 0，作为「只执行一次」的闸门；
// 返回实际扣到的金额（0 = 本次没有需要扣的）。
//
// 为什么这一处保留 GREATEST(0, …)：clamp 方向是对的——到期回收的是白给的
// 额度，绝不能把用户自己充的钱扣成负数。与审查 #2 里被删掉的
// GREATEST(0, balance + delta) 不是一回事：那个掩盖了「扣不到」的事实，
// 这个只是把「最多扣到 0」这条规则写进语句。
func deductGrantedExpiryInTx(tx *mydb.Tx, userID int, amount float64, guard bool) (float64, error) {
	if amount <= 0 {
		return 0, nil
	}
	stmt := "UPDATE users SET granted_balance = GREATEST(0, granted_balance - ?), " +
		"balance = GREATEST(0, balance - ?) WHERE id = ?"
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
		truncateString("赠送到期："+FmtMoney(amount, 6)+" 元未使用额度失效（已从余额扣减）", 200),
		"system"); err != nil {
		return 0, err
	}
	return roundTo(amount, 6), nil
}
