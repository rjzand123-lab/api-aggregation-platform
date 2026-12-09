// 余额支付的建单与幂等（从 balancepurchase.go 拆出）。
//
// 拆分依据是职责：那边讲「买什么、怎么定价、提交之后怎么发货」，
// 本文件只讲「怎么把一次购买变成一行不可重复的订单」。后者是防重复扣钱
// 的唯一关口，单独放一处才审得清楚。
package app

import (
	"strings"

	"aiapigo/internal/mydb"
)

// balancePurchaseByIdem 幂等命中：该幂等键已经买过就返回那一单（未命中返回 nil）
//
// 这里只读，真正的裁决在唯一索引上（并发下两个请求都会查不到，只有一个
// 能 INSERT 成功）。先查一次是为了让「重试」这条常见路径不必走到扣款语句。
func (a *App) balancePurchaseByIdem(userID int, idem string) *BalancePurchaseResult {
	idem = strings.TrimSpace(idem)
	if a == nil || a.DB == nil || userID <= 0 || idem == "" || !a.payOrderCols().hasBalancePay {
		return nil
	}
	row, err := a.DB.QueryRow(
		"SELECT out_trade_no FROM pay_orders WHERE user_id = ? AND balance_idem = ? LIMIT 1",
		userID, idem)
	if err != nil || row == nil {
		return nil
	}
	order, err := a.PayOrderByNo(strOf(row, "out_trade_no"))
	if err != nil || order == nil {
		return nil
	}
	// 幂等命中也要补一次发货：上一次可能停在「钱扣了、货没发」（进程崩了）。
	// deliverPaidOrderGuarded 自己有闸门，重复调用不会发第二次。
	a.deliverPaidOrderGuarded(order)
	w := a.BillingWallet(userID)
	return &BalancePurchaseResult{
		Order: order, AmountFen: order.Amount,
		BalanceAfter: w.Balance, TopupAfter: w.ToppedUp, Duplicated: true,
	}
}

// createBalancePaidOrder 扣款 + 落一条已支付订单（同一事务）
//
// 事务内只有两条写语句，顺序是「先扣钱、再落单」：唯一键冲突发生在落单那一步，
// 冲突即回滚，扣款随之撤销——所以重复提交不会多扣钱。
func (a *App) createBalancePaidOrder(userID, amountFen int, subject, productID string,
	snap *productSnapshot, idem string) (*PayOrder, error) {
	idem = strings.TrimSpace(idem)
	if amountFen <= 0 {
		return nil, payUserErr("金额不合法")
	}
	if !balanceIdemValid(idem) {
		return nil, payUserErr("请求标识不合法，请刷新页面后重试")
	}
	// 建单前置：先把已过期的赠送额结算掉。
	//
	// 不结算的话，users.balance 里还挂着「已过期但没扣掉」的赠送额，
	// 减掉 granted_balance 之后「充值余额」会算小，用户明明够钱却买不了。
	a.expireGrantBatchesInto(userID)
	// 列还没加上（迁移窗口）时拒绝，而不是降级成在线支付：
	// 降级会变成「用户点了余额支付，结果被拉去扫码」，比报错更难理解。
	if !a.payOrderCols().hasBalancePay {
		return nil, payUserErr("余额支付暂不可用，请稍后重试")
	}
	outTradeNo, err := NewOutTradeNo()
	if err != nil {
		return nil, err
	}
	order := &PayOrder{
		OutTradeNo: outTradeNo, UserID: userID,
		Amount: amountFen, Subject: strings.TrimSpace(subject),
		Status: PayStatusPaid, ProductID: productID,
		PayMethod: PayMethodBalance, BalanceIdem: idem,
	}
	stockState := ""
	if productID != "" {
		stockState = StockStateReserved
	}
	err = a.DB.Tx(func(tx *mydb.Tx) error {
		if e := debitTopupInTx(tx, userID, amountFen); e != nil {
			return e
		}
		if e := insertPayOrderTx(tx, a, order, productID, stockState, snap); e != nil {
			return e
		}
		// paid_at 必须在建单时就写：崩溃恢复的扫描条件是「PAID + 未发货 +
		// paid_at 早于宽限期」，paid_at 为空会让这张单永远捞不回来。
		if _, _, e := tx.Exec(
			"UPDATE pay_orders SET paid_at = NOW() WHERE out_trade_no = ? AND paid_at IS NULL",
			order.OutTradeNo); e != nil {
			return e
		}
		return writePurchaseLogInTx(tx, userID, amountFen, subject)
	})
	if err != nil {
		// 充值余额不够：把 SQL 读到的两个数换成用户看得懂的一句话
		if te := asTopupShort(err); te != nil {
			return nil, topupShortErr(te.Need, te.Have)
		}
		// 唯一键冲突 = 并发重复提交：读回赢的那一单原样返回，钱没有再扣
		if isDuplicateRowErr(err) {
			if r := a.balancePurchaseByIdem(userID, idem); r != nil {
				return r.Order, nil
			}
		}
		return nil, err
	}
	// 返回**从库里读回来的**那一单，而不是上面那个内存对象（2026-12-09 修）
	//
	// 内存里的 order 只填了写库用的字段，快照（product_kind / snap_*）没有
	// 赋值，因此 HasSnapshot 恒为 false。发货侧据「有没有快照」判断这单是
	// 额度包还是充值：自定义额度包**没有商品行**，货全在快照里，判成
	// 「没有商品」就会走充值兜底——把刚扣掉的钱原样充回余额。
	//
	// 失败形态极隐蔽：不报错、订单标 PAID、余额也确实变了（变回原样），
	// 只有用户知道自己没拿到额度包。
	//
	// 不在这里手工补 HasSnapshot 等字段：那等于把「列 → 结构体」的读逻辑
	// 抄第二份，加列时必然漂移。读一次库的代价可以忽略，且保证发货依据
	// 就是落库事实。
	if saved, rerr := a.PayOrderByNo(order.OutTradeNo); rerr == nil && saved != nil {
		return saved, nil
	}
	return order, nil
}

// balanceIdemValid 幂等键的形状校验
//
// 只接受 8~64 位字母数字与 - _：它是唯一索引的一部分，也进 SQL 参数，
// 放宽到任意字符没有任何收益，只多一类注入面。
func balanceIdemValid(idem string) bool {
	if len(idem) < 8 || len(idem) > 64 {
		return false
	}
	for i := 0; i < len(idem); i++ {
		c := idem[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}
