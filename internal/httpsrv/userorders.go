// 用户端「我的订单」：列表查询与续付（2026-12-05）。
//
// ## 为什么用户端也需要订单列表
//
// 在此之前用户只有一个入口能找回订单：**记得单号**去打 pay_status。
// 实际场景是「我刚才点了个支付没付成，现在想接着付」——那时用户手上
// 什么都没有，只能去钱包看流水，而流水记的是余额变动、没有订单号，
// 充值失败的单在流水里根本不存在。
//
// ## 与钱包流水的分工
//
//	钱包流水：钱变了多少（recharge / consume / grant …）
//	我的订单：付了哪一笔（订单号、金额、状态、能不能续付）
//
// 两者不可互相替代：一笔 CREATED 的单在流水里没有任何记录，而一条
// consume 流水也没有订单号。
//
// ## 安全边界
//
// 所有查询**强制带 user_id = ?**，不做「先查再比对」——把归属写进 SQL
// 条件，任何构造出来的 out_trade_no 都查不到别人的单。续付同理。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// userOrdersHandler 路由适配器（需要登录，但不需要 session 对象）
func userOrdersHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, _ *session, user map[string]any) {
	uid := appInt(user, "id")
	switch route {
	case "user_orders":
		s.userOrdersList(w, r, uid)
	case "pay_repay":
		s.userPayRepay(w, r, uid)
	default:
		apiErr(w, "未知接口", 404)
	}
}

// userOrdersList 我的订单列表
//
// 参数：page（从 1 起）、status（空=全部，只允许 CREATED/PAID/CLOSED/REFUNDED/FAILED）
//
// 分页大小与钱包流水一致（20）：两个页面并排出现在侧栏，页长不同会让人
// 以为哪个漏了数据。
func (s *Server) userOrdersList(w http.ResponseWriter, r *http.Request, uid int) {
	page := app.MaxInt(1, app.AtoiSafe(r.URL.Query().Get("page")))
	const per = 20

	where := " WHERE user_id = ?"
	args := []any{uid}

	// 状态白名单：用户端只关心「能不能付」与「付过没」，不需要 PAYING
	if st := strings.TrimSpace(r.URL.Query().Get("status")); st != "" {
		switch st {
		case app.PayStatusCreated, app.PayStatusPaid, app.PayStatusClosed,
			app.PayStatusRefunded, app.PayStatusFailed:
			where += " AND status = ?"
			args = append(args, st)
		}
	}

	total := 0
	if row, err := s.App.DB.QueryRow("SELECT COUNT(*) AS c FROM pay_orders"+where, args...); err == nil {
		total = intOfAny(row, "c")
	}
	// pay_method 只在列存在时读（迁移窗口内 SELECT 不存在的列会让整个列表报错）
	payCol := "'' AS pay_method, "
	if s.App.PayOrderSchemaHasBalancePay() {
		payCol = "pay_method AS pay_method, "
	}
	rows, err := s.App.DB.Query(
		"SELECT out_trade_no AS out_trade_no, order_no AS order_no, amount AS amount, "+
			payCol+
			"pay_amount AS pay_amount, subject AS subject, status AS status, "+
			"COALESCE(product_id, '') AS product_id, deliver_state AS deliver, "+
			"COALESCE(DATE_FORMAT(paid_at, '%Y-%m-%d %H:%i:%s'), '') AS paid_at, "+
			"DATE_FORMAT(created_at, '%Y-%m-%d %H:%i:%s') AS created_at "+
			"FROM pay_orders"+where+" ORDER BY id DESC LIMIT ? OFFSET ?",
		append(args, per, (page-1)*per)...)
	if err != nil {
		apiErr(w, "查询失败", 500)
		return
	}

	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		items = append(items, userOrderToMap(row))
	}
	// 给本页订单补上退款状态（2026-12-07）：一次额外查询，只查本页单号。
	// 没有这一步，前端只能靠「再开一个接口」才知道该显示「申请退款」
	// 还是「审核中」，而每张卡都发一次请求会把列表页打成 N+1。
	s.attachRefundState(uid, items)
	pages := (total + per - 1) / per
	if pages < 1 {
		pages = 1
	}
	apiOK(w, map[string]any{
		"items": items,
		"total": total,
		"page":  page,
		"pages": pages,
	})
}

// userOrderToMap 订单行 → 前端字段
//
// ## 为什么不下发 pay_url / pay_page
//
// pay_url 对当面付是「内容串」、对微信是 weixin:// 协议，直接给前端当链接
// 用会打不开；而 pay_page 依赖平台单号，**已关闭的单在平台侧也已经关了**，
// 点进去是一张付不了的单。
//
// 所以续付统一走 pay_repay（新建一笔），而不是把旧链接丢回去。
// 列表里只给「能不能续付」这个结论（can_repay），由后端判定。
func userOrderToMap(row map[string]any) map[string]any {
	status := strOf(row, "status")
	return map[string]any{
		"out_trade_no": strOf(row, "out_trade_no"),
		"order_no":     strOf(row, "order_no"),
		"amount":       intOfAny(row, "amount"),
		"pay_amount":   intOfAny(row, "pay_amount"),
		"subject":      strOf(row, "subject"),
		"status":       status,
		"status_text":  userOrderStatusText(status),
		// 支付方式：空串 = 在线支付，balance = 充值余额支付。
		// 前端据此在「退款」入口上写清钱退到哪里（余额支付只能退回余额）。
		"pay_method": strOf(row, "pay_method"),
		"product_id": strOf(row, "product_id"),
		"deliver":    strOf(row, "deliver"),
		"paid_at":    strOf(row, "paid_at"),
		"created_at": strOf(row, "created_at"),
		// 只有「待支付」的单能续付：其余状态要么钱已到账，要么这笔单
		// 在平台侧已关闭/失败，再付也收不到货
		"can_repay": status == app.PayStatusCreated,
	}
}

// userOrderStatusText 状态 → 用户能看懂的话
//
// 不用内部状态名（CREATED 对用户是噪音），也不说「失败」这种让人
// 以为钱丢了的词——未付款的单在用户视角是「没付」，不是「失败」。
func userOrderStatusText(status string) string {
	switch status {
	case app.PayStatusCreated, app.PayStatusPaying:
		return "待支付"
	case app.PayStatusPaid:
		return "已支付"
	case app.PayStatusClosed:
		return "已关闭"
	case app.PayStatusRefunded:
		return "已退款"
	case app.PayStatusFailed:
		return "下单失败"
	}
	return status
}
