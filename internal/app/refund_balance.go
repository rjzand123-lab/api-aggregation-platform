// 余额支付订单的退款：钱必须退回**余额**（2026-12-08）。
//
// ## 它补的是什么洞
//
// 退款审核原本只做三件事：退款单通过、订单 PAID → REFUNDED、作废额度批次。
// 那套逻辑默认「钱是走支付平台收的，实际打款在线下完成」。
//
// 余额支付不同：钱是我们自己当场从余额里扣的，没有平台单可退。若只作废批次
// 而不退余额，用户就是「包没了、钱也没了」——比不退款更糟。
//
// 所以这里按支付方式分流：
//
//	pay_method = ''        在线支付 → 原有行为（线下/渠道后台打款）
//	pay_method = 'balance' 余额支付 → 事务内把审批金额加回余额
//
// 判据取自订单行本身，不由审核人填：让「这笔钱当初从哪来」变成一个
// 可查询的事实，而不是一句人工判断。
package app

import "aiapigo/internal/mydb"

// orderPaidByBalance 该订单是否为余额支付
//
// 列不存在（迁移窗口）时返回 false：退回原有退款行为，不会因为一次误判
// 而给用户凭空加钱。
func (a *App) orderPaidByBalance(outTradeNo string) bool {
	if a == nil || a.DB == nil || outTradeNo == "" || !a.payOrderCols().hasBalancePay {
		return false
	}
	row, err := a.DB.QueryRow(
		"SELECT pay_method FROM pay_orders WHERE out_trade_no = ? LIMIT 1", outTradeNo)
	if err != nil || row == nil {
		return false
	}
	return strOf(row, "pay_method") == PayMethodBalance
}

// refundBalanceBackInTx 事务内把退款金额加回余额（仅余额支付订单）
//
// 写一条 type=refund 的流水：钱包页上必须看得见「这笔钱是退款退回来的」，
// 否则用户看到余额变大却找不到原因，会当成系统出错。
func refundBalanceBackInTx(tx *mydb.Tx, userID int, amountFen int, outTradeNo string) error {
	yuan := roundTo(float64(amountFen)/100, 6)
	if yuan <= 0 {
		return nil
	}
	if _, _, err := tx.Exec("UPDATE users SET balance = balance + ? WHERE id = ?", yuan, userID); err != nil {
		return err
	}
	row, err := tx.QueryRow("SELECT balance FROM users WHERE id = ? LIMIT 1", userID)
	if err != nil {
		return err
	}
	if row == nil {
		return errUserNotFound
	}
	_, _, err = tx.Exec(
		"INSERT INTO balance_logs (user_id, type, amount, balance_after, grant_part, remark, operator) "+
			"VALUES (?,?,?,?,?,?,?)",
		userID, AuditTypeRefund, yuan, roundTo(floatOf(row, "balance"), 6), 0,
		TruncRunes("余额支付订单退款："+outTradeNo+" 退回 "+FmtMoney(yuan, 6)+" 元", 200),
		"system")
	return err
}
