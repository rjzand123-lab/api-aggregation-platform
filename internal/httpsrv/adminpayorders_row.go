// 管理端订单列表的行查询与字段转换。
//
// 从 adminpayorders.go 拆出（2026-12-05）：那边管「筛选条件怎么拼」，
// 本文件管「查出来怎么变成前端能渲染的行」。两者的变更理由不同——
// 加筛选条件是运营需求，加展示字段是产品需求。
package httpsrv

import (
	"aiapigo/internal/app"
)

// payOrderRows 查一页订单
//
// ## 为什么 LEFT JOIN users
//
// 只给 user_id 的话运营还得再去用户页搜一遍，而「这是谁买的」恰恰是
// 订单列表最主要的用途。LEFT 而不是 INNER：用户被删了订单仍然要显示
// （钱的事不能因为用户没了就消失）。
//
// ## 为什么用 mydb 的 Query 而不是手动 Scan
//
// 本项目的 DB 封装把 Query 的返回值直接转成 []map[string]any（见
// internal/mydb/mydb.go:120），省掉逐列 Scan 与 Close。代价是列名要与
// SQL 别名严格对应——所以下面每列都写了别名。
func (s *Server) payOrderRows(where string, args []any, per, page int) ([]map[string]any, error) {
	sql := "SELECT o.id AS id, o.out_trade_no AS out_trade_no, o.order_no AS order_no, " +
		"o.user_id AS user_id, o.amount AS amount, o.pay_amount AS pay_amount, " +
		"o.subject AS subject, COALESCE(o.product_id, '') AS product_id, " +
		"o.status AS status, o.deliver_state AS deliver, o.review_state AS review, " +
		"COALESCE(DATE_FORMAT(o.expire_at, '%Y-%m-%d %H:%i:%s'), '') AS expire_at, " +
		"COALESCE(DATE_FORMAT(o.paid_at, '%Y-%m-%d %H:%i:%s'), '') AS paid_at, " +
		"DATE_FORMAT(o.created_at, '%Y-%m-%d %H:%i:%s') AS created_at, " +
		"COALESCE(u.username, '') AS username " +
		"FROM pay_orders o LEFT JOIN users u ON u.id = o.user_id" +
		where + " ORDER BY o.id DESC LIMIT ? OFFSET ?"

	rows, err := s.App.DB.Query(sql, append(args, per, (page-1)*per)...)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, payOrderToMap(row))
	}
	return out, nil
}

// payOrderToMap 订单行 → 前端契约字段
//
// 字段名与用户端 pay_status / pay_create 保持一致（out_trade_no / order_no /
// amount / status），前端不需要为管理端再记一套名字。
func payOrderToMap(row map[string]any) map[string]any {
	status := strOf(row, "status")
	deliver := strOf(row, "deliver")
	return map[string]any{
		"id":           intOfAny(row, "id"),
		"out_trade_no": strOf(row, "out_trade_no"),
		"order_no":     strOf(row, "order_no"),
		"user_id":      intOfAny(row, "user_id"),
		"username":     strOf(row, "username"),
		"amount":       intOfAny(row, "amount"),
		"pay_amount":   intOfAny(row, "pay_amount"),
		"subject":      strOf(row, "subject"),
		"product_id":   strOf(row, "product_id"),
		"status":       status,
		"deliver":      deliver,
		"deliver_text": deliverText(deliver, status),
		// review / review_text：平台已付但本地已关单的单，运营需要一眼看到
		"review":      strOf(row, "review"),
		"review_text": reviewText(strOf(row, "review")),
		"expire_at":    strOf(row, "expire_at"),
		"paid_at":      strOf(row, "paid_at"),
		"created_at":   strOf(row, "created_at"),
	}
}

// deliverText 发货状态 → 运营能直接看懂的一句话
//
// 空串要分两种含义（见 payorder_platform.go 的注释）：自定义金额充值
// 本来就不需要发货，而商品单「还没走到发货」是因为还没付款。
// 混成一句「未发货」会让运营以为有单卡住了。
func deliverText(state, status string) string {
	switch state {
	case app.DeliverStateDone:
		return "已发货"
	case app.DeliverStateFailed:
		return "发货失败"
	case app.DeliverStatePartial:
		return "部分发货"
	}
	// 空串：未付款的单是「待支付」，已付款却没状态才是真异常
	if status == app.PayStatusPaid {
		return "已付未标记"
	}
	return "—"
}

// reviewText 人工复核标记 → 运营能直接看懂的一句话
//
// 这类单的共同点是「钱已经到平台、货没发，且不会自动恢复」，
// 所以文案必须写成可执行的动作，而不是状态名。
func reviewText(state string) string {
	switch state {
	case app.ReviewPaidLocalClosed:
		return "平台已付但本地已关单，需人工补发或退款"
	}
	return ""
}
