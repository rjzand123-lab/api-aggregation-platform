// 余额购买的「扣款」与「流水」两条语句（从 balancepurchase.go 拆出）。
//
// 拆分理由：那边讲「一次余额购买怎么走完」（幂等、事务、发货顺序），
// 本文件只讲「怎么从余额里只扣充值部分、流水怎么写」。后者是整个功能里
// 唯一会动钱的一处 SQL，单独放一处才审得清楚。
package app

import (
	"errors"

	"aiapigo/internal/mydb"
)

// errTopupShort 充值余额不足（对外文案由调用方用 topupShortErr 生成，
// 这里只带「差多少」这个数字，因为只有 SQL 读到的值才是权威的）
var errTopupShort = errors.New("app: 充值余额不足")

// debitTopupInTx 从「充值余额」里扣一笔，赠送余额一分不动。
// 判据 balance - GREATEST(granted_balance,0) >= 金额 全写在 WHERE 里，
// 同时表达「够不够」与「并发安全」：并发请求只有一条能在行锁下通过。
// granted_balance 钳 0 是防脏数据（历史 bug 遗留），方向是宁可少买。
func debitTopupInTx(tx *mydb.Tx, userID, amountFen int) error {
	amount := float64(amountFen) / 100
	// 条件里两处都要用同一个「钳 0 后的赠送额」，否则判据与扣减各算一次
	// 会出现「判过得了、扣下去却不够」。
	const cond = "balance - GREATEST(granted_balance, 0) >= ?"
	affected, _, err := tx.Exec(
		"UPDATE users SET balance = balance - ? WHERE id = ? AND "+cond,
		amount, userID, amount)
	if err != nil {
		return err
	}
	if affected == 1 {
		return nil
	}
	// 影响 0 行有两种：用户不存在 / 充值余额不够。两者对外都必须给
	// 「不够」这句话——说「用户不存在」既没用也泄露内部状态。
	row, qerr := tx.QueryRow(
		"SELECT balance, GREATEST(granted_balance, 0) AS g FROM users WHERE id = ? LIMIT 1", userID)
	if qerr != nil || row == nil {
		return errUserNotFound
	}
	have := roundTo(floatOf(row, "balance")-floatOf(row, "g"), 6)
	return &topupShortError{Need: amount, Have: have}
}

// topupShortError 充值余额不足（携带应收与实有，供上层拼文案）
type topupShortError struct {
	Need float64
	Have float64
}

func (e *topupShortError) Error() string { return errTopupShort.Error() }

// asTopupShort 取出充值余额不足的明细（不是该错误时返回 nil）
func asTopupShort(err error) *topupShortError {
	var te *topupShortError
	if errors.As(err, &te) {
		return te
	}
	return nil
}

// writePurchaseLogInTx 写一条余额流水（type=consume）：前端类型名表是固定清单，
// 新造类型会显示成英文原词；本次扣款在账务上就是消费，买的是哪个包写 remark。
// grant_part 恒为 0——本功能一分赠送额都不扣，否则反算消费分项会算错。
func writePurchaseLogInTx(tx *mydb.Tx, userID, amountFen int, subject string) error {
	amount := -float64(amountFen) / 100
	row, err := tx.QueryRow("SELECT balance FROM users WHERE id = ? LIMIT 1", userID)
	if err != nil || row == nil {
		return errUserNotFound
	}
	balanceAfter := roundTo(floatOf(row, "balance"), 6)
	_, _, err = tx.Exec(
		"INSERT INTO balance_logs (user_id, type, amount, balance_after, grant_part, remark, operator) "+
			"VALUES (?,?,?,?,?,?,?)",
		userID, "consume", amount, balanceAfter, 0,
		truncateUTF8(TruncRunes("余额购买 "+subject, 200), 200), "balance_pay")
	return err
}
