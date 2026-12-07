// 发货待核对订单的**只报告**清单：自动恢复修不了的那部分。
//
// 从 paydeliver_recover.go 拆出（那个文件超 200 行目标线）。拆分依据是
// 职责：那边回答「哪些单可以自动补发」（会改资金），本文件回答「哪些单
// 只能人工看」（只打日志）。一个改钱、一个不改钱，审查关注点完全不同。
package app

import "log"

// PayDeliverAuditStuck 只报告「不符合自动恢复条件」的可疑订单
//
// ## 为什么需要这个函数
//
// 自动恢复的判据刻意收得很紧（见 paydeliver_recover.go 文件头）。收紧的
// 代价是：**不符合条件的单永远不会被任何人处理**。生产库里就有一笔——
// id=889，PAID 但 paid_at 为 NULL，商品 2203 已被删除，余额/额度包/月卡
// 全都没有记录。它既不进自动恢复候选（缺 paid_at、商品不存在），
// 也不会有人主动去查，于是「钱收了、货没发」这件事静悄悄地躺着。
//
// 所以恢复任务必须同时做两件事：能修的自动修，不能修的**喊出来**。
// 本函数就是那个喊的动作：每轮把可疑单打成一条可搜索的日志。
//
// ## 为什么只打日志、不自动处理
//
// 三类可疑单的处理动作完全不同，猜错都是资金事故：
//
//	缺 paid_at     → 可能是旧版本写的单，也可能是入账时崩了；要不要补发
//	                 取决于余额是否已到账，只能人工看流水
//	商品已删       → 已按充值兜底的话不能再补（会加两次钱）
//	记录停在 APPLYING → 副作用可能已落库，补发就是重复发货
//
// 自动做任何一种都是在赌，赌输就是白送。
func (a *App) PayDeliverAuditStuck() int {
	if a == nil || a.DB == nil {
		return 0
	}
	// 只看最近 30 天：更早的单属于历史遗留，每轮都喊一遍会把日志刷爆，
	// 反而盖住新出的事故。
	since := a.Now().AddDate(0, 0, -30).Format("2006-01-02 15:04:05")
	rows, err := a.DB.Query(
		"SELECT o.out_trade_no AS out_trade_no, o.user_id AS user_id, "+
			"o.product_id AS product_id, o.amount AS amount, o.paid_at AS paid_at "+
			"FROM pay_orders o LEFT JOIN products p ON p.id = o.product_id "+
			"WHERE o.status=? AND (o.deliver_state='' OR o.deliver_state IS NULL) "+
			"AND o.created_at >= ? "+
			// product_id 为空的**快照单**（自定义额度包）不算「商品已删」：
			// 它们本来就没有商品行，货全在快照里。不加这个条件，每笔
			// 自定义单都会被报成「商品不存在」，真事故反而被淹没。
			"AND (o.paid_at IS NULL OR (p.id IS NULL AND o.product_kind IS NULL)) "+
			"ORDER BY o.id ASC LIMIT ?",
		PayStatusPaid, since, deliverRecoverBatch)
	if err != nil {
		log.Printf("pay: 扫描可疑发货订单失败: %v", err)
		return 0
	}
	for _, row := range rows {
		no := strOf(row, "out_trade_no")
		if no == "" {
			continue
		}
		reason := "商品不存在（可能已删除）"
		if strOf(row, "paid_at") == "" {
			reason = "paid_at 为空（入账未完成或旧版本写入）"
		}
		log.Printf("pay: 【发货待核对·不会自动处理】out_trade_no=%s user_id=%d "+
			"product_id=%s amount_fen=%d 原因: %s",
			no, intOf(row, "user_id"), strOf(row, "product_id"),
			intOf(row, "amount"), reason)
	}
	return len(rows)
}
