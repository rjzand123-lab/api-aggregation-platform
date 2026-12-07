// 充值类订单退款时的余额回收（2026-12-07）。
//
// ## 为什么需要这一块
//
// 额度包退款靠「作废批次」把货收回来；充值订单（kind=topup 或自定义金额）**没有批次**，
// 只把订单标成 REFUNDED 的话，用户既拿回了钱、余额又还在账上——退一次等于赚一次。
// 所以充值类必须在同一个事务里把「未消费的充值余额」扣掉。
//
// ## 可退上限为什么是「余额 − 有效赠送余额」
//
// users.balance 里含赠送额（钱包页正是用 Balance − Granted 反算充值余额）。
// 赠送额是平台白给的，不能随退款套现，所以先减掉再判上限。
// 「已消费掉的钱自然不在余额里」——按未消费余额退这条政策，用一个减法就实现了，
// 不需要再去重放消费流水。
//
// ## 审批期间余额被花掉怎么办
//
// 审批前查一次上限、事务里再用条件更新（扣完不得为负）扣一次：
// 影响行数为 0 说明余额已经变了，直接回滚并让审核人刷新重看，
// 绝不「按旧金额硬扣」或「扣成负数」。钱的事宁可让人多点一次。
package app

import (
	"errors"
	"math"

	"aiapigo/internal/mydb"
)

// errRefundBalanceShort 审批时余额已不足（并发消费 / 金额填多了）
var errRefundBalanceShort = errors.New("余额不足，无法回收该笔退款")

// refundClawbackSQL 从余额回收退款金额（原子条件：扣完不得为负）
const refundClawbackSQL = "UPDATE users SET balance = balance - ? WHERE id = ? AND balance - ? >= 0"

// refundNeedsClawback 该退款单是否走「余额回收」而不是「作废批次」
//
// 判据只看 BatchID：有批次说明是额度包，作废批次就够；
// 没批次（充值、月卡、历史批次未回填订单号）必须从余额收，
// 否则就是「钱退了、货还在」。
func refundNeedsClawback(r *PayRefund) bool {
	return r.BatchID <= 0
}

// refundSpendableFen 该用户当前「可退的充值余额」（分）
//
// 负数一律钳 0：赠送额大于余额是脏数据，按 0 处理比按负数放过安全。
func (a *App) refundSpendableFen(userID int) (int64, error) {
	if userID <= 0 {
		return 0, errUserNotFound
	}
	row, err := a.DB.QueryRow(
		"SELECT balance, granted_balance FROM users WHERE id = ? LIMIT 1", userID)
	if err != nil {
		return 0, err
	}
	if row == nil {
		return 0, errUserNotFound
	}
	spendable := roundTo(floatOf(row, "balance")-floatOf(row, "granted_balance"), 6)
	if spendable <= 0 {
		return 0, nil
	}
	return int64(math.Round(spendable * 100)), nil
}

// refundClawbackInTx 事务内回收退款金额，返回实际扣掉的元数
//
// 写一条 balance_logs(type=refund)：账本上必须看得见「这笔钱是退款冲回的」，
// 否则用户看到余额变小却找不到原因。
func refundClawbackInTx(tx *mydb.Tx, r *PayRefund, amountFen int) (float64, error) {
	yuan := roundTo(float64(amountFen)/100, 6)
	if yuan <= 0 {
		return 0, nil
	}
	affected, _, err := tx.Exec(refundClawbackSQL, yuan, r.UserID, yuan)
	if err != nil {
		return 0, err
	}
	if affected != 1 {
		return 0, errRefundBalanceShort
	}
	row, err := tx.QueryRow("SELECT balance FROM users WHERE id = ?", r.UserID)
	if err != nil {
		return 0, err
	}
	if row == nil {
		return 0, errUserNotFound
	}
	if _, _, err := tx.Exec(
		"INSERT INTO balance_logs (user_id, type, amount, balance_after, grant_part, remark, operator) "+
			"VALUES (?,?,?,?,?,?,?)",
		r.UserID, AuditTypeRefund, -yuan, roundTo(floatOf(row, "balance"), 6), 0,
		truncateString("订单退款："+r.OutTradeNo+" 回收 "+FmtMoney(yuan, 6)+" 元", 200),
		"system"); err != nil {
		return 0, err
	}
	return yuan, nil
}
