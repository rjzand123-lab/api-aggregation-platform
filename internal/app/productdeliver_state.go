// 发货结果的**落库与留痕**：把「发成了 / 没发成 / 发了一半」写回订单。
//
// 从 productdeliver.go 拆出（原文件超 200 行目标线）。拆分依据是职责：
// 那个文件回答「该发什么货」，本文件回答「发完之后怎么记账、怎么让人接手」。
// 两者的改动原因完全不同——加一种商品只动前者，改留痕口径只动后者。
package app

import "log"

// markDeliver 写订单的发货状态（带 status='PAID' 条件，只标已确认收款的单）
//
// 写失败只记日志：它是旁路信息，不能因为标记失败就影响已经完成的入账。
func (a *App) markDeliver(order *PayOrder, state string) {
	if _, _, err := a.DB.Exec(
		"UPDATE pay_orders SET deliver_state=? WHERE out_trade_no=? AND status=?",
		state, order.OutTradeNo, PayStatusPaid); err != nil {
		log.Printf("pay: 写发货状态失败 out_trade_no=%s state=%s: %v",
			order.OutTradeNo, state, err)
	}
}

// deliverNeedManual 什么都没发出去：记一条能被搜到的日志，标成需人工补发
//
// 日志里把订单号、用户、商品、金额全带上：这是运维唯一的入口，只写一句
// 「发货失败」的话，人还得按时间翻日志找是哪一单。
//
// 不在这里重试或自动退款：重试可能重复发货（额度包其实已插进去、只是
// 后面的等级更新失败），退款要走支付平台且不可逆。都必须由人看着账目决定。
func (a *App) deliverNeedManual(order *PayOrder, reason string) {
	log.Printf("pay: 【发货失败·需人工补发】out_trade_no=%s user_id=%d product_id=%s "+
		"subject=%q amount_fen=%d 原因: %s",
		order.OutTradeNo, order.UserID, order.ProductID, order.Subject, order.Amount, reason)
	a.markDeliver(order, DeliverStateFailed)
}

// deliverPartial 只发了一半：额度包已入库、等级没提上
//
// 单独一条日志与状态，是为了让补救动作唯一确定——只补等级，绝不重发包。
// 若与 deliverNeedManual 合并，运维看到「发货失败」的第一反应就是补发整单，
// 而包里那份额度用户已经拿到了，再补一份就是白送。
func (a *App) deliverPartial(order *PayOrder, reason string) {
	log.Printf("pay: 【发货不完整·需人工补等级】out_trade_no=%s user_id=%d product_id=%s "+
		"amount_fen=%d 原因: %s",
		order.OutTradeNo, order.UserID, order.ProductID, order.Amount, reason)
	a.markDeliver(order, DeliverStatePartial)
}
