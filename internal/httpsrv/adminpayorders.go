// 管理端订单列表：筛选、分页、明细行转换（2026-12-05）。
//
// ## 为什么需要这个接口
//
// 在此之前订单表只能靠单号一个个查（用户端 pay_status）或者直接进数据库。
// 对账时「今天收了多少钱、哪些单发货失败了、某个用户付了几笔」这些问题
// 全都没有入口——运营只能看钱包流水（余额变动），而流水里没有平台单号、
// 没有订单状态、也没有发货结果。
//
// ## 只读
//
// 本接口**不写库、不打平台**：它只读 pay_orders。手动「同步查单」是另一条
// 路由（会打平台并可能入账），刻意分开——列表页刷新时不该有副作用。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminPayOrdersList 订单列表（分页 + 筛选）
//
// 筛选参数（都走 URL query，与日志页一致）：
//
//	page      页码，从 1 起
//	status    CREATED / PAID / CLOSED / REFUNDED / FAILED（空 = 全部）
//	q         我方单号或平台单号，支持前缀匹配
//	user_id   按用户筛选
//	deliver   发货状态：DONE / FAILED / PARTIAL / NONE（空 = 全部）
//	days      最近 N 天（空 = 不限，最大 365）
func (s *Server) adminPayOrdersList(w http.ResponseWriter, r *http.Request) {
	page := app.MaxInt(1, app.AtoiSafe(r.URL.Query().Get("page")))
	const per = 30

	where, args := s.payOrderFilter(r)
	total := s.payOrderCount(where, args)
	rows, err := s.payOrderRows(where, args, per, page)
	if err != nil {
		apiErr(w, "查询失败", 500)
		return
	}

	pages := (total + per - 1) / per
	if pages < 1 {
		pages = 1
	}
	// 汇总随列表一起下发：运营看这一页时最想知道的是「这批单收了多少钱」，
	// 让他自己按行加是没意义的。口径是**已入账**（PAID），未付的不算钱。
	apiOK(w, map[string]any{
		"items": rows,
		"total": total,
		"page":  page,
		"pages": pages,
		"sum":   s.payOrderSum(where, args),
	})
}

// payOrderFilter 把 URL 参数翻成 WHERE 子句
//
// 所有条件都走参数绑定（?），不拼字符串：单号与 user_id 都来自请求，
// 拼接就是 SQL 注入。status 虽然只有几个合法值，也同样走绑定——
// 「这个值我很确定」是最容易出错的一类判断。
func (s *Server) payOrderFilter(r *http.Request) (string, []any) {
	q := r.URL.Query()
	var cond []string
	var args []any

	if st := strings.TrimSpace(q.Get("status")); st != "" {
		// 白名单：不认识的值直接忽略而不是拼进去
		switch st {
		case app.PayStatusCreated, app.PayStatusPaying, app.PayStatusPaid,
			app.PayStatusClosed, app.PayStatusRefunded, app.PayStatusFailed:
			cond = append(cond, "status = ?")
			args = append(args, st)
		}
	}
	if kw := strings.TrimSpace(q.Get("q")); kw != "" {
		// 前缀匹配（LIKE 'kw%'）而不是 %kw%：后者用不上唯一索引，
		// 而单号查询本来就是「我知道开头」的场景
		kw = escapeLike(kw)
		cond = append(cond, "(out_trade_no LIKE ? OR order_no LIKE ?)")
		args = append(args, kw+"%", kw+"%")
	}
	if uid := app.AtoiSafe(q.Get("user_id")); uid > 0 {
		cond = append(cond, "user_id = ?")
		args = append(args, uid)
	}
	if d := strings.TrimSpace(q.Get("deliver")); d != "" {
		switch d {
		case "DONE":
			cond = append(cond, "deliver_state = ?")
			args = append(args, app.DeliverStateDone)
		case "FAILED":
			cond = append(cond, "deliver_state = ?")
			args = append(args, app.DeliverStateFailed)
		case "PARTIAL":
			cond = append(cond, "deliver_state = ?")
			args = append(args, app.DeliverStatePartial)
		case "NONE":
			// 空串 = 无需发货（自定义金额充值）或还没走到发货
			cond = append(cond, "deliver_state = ''")
		}
	}
	// review=1 只看「平台已付但本地已关单/失败」的单（2026-12-06）
	//
	// 这类单是钱收了、货没发，且不会自动恢复——必须让运营能一眼筛出来，
	// 否则它只存在于一行日志里，第二天就没人知道有这回事。
	if q.Get("review") == "1" {
		cond = append(cond, "review_state <> ''")
	}
	if days := app.AtoiSafe(q.Get("days")); days > 0 {
		if days > 365 {
			days = 365
		}
		cond = append(cond, "created_at >= DATE_SUB(NOW(), INTERVAL ? DAY)")
		args = append(args, days)
	}

	if len(cond) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(cond, " AND "), args
}

// escapeLike 转义 LIKE 通配符
//
// 单号里理论上不会出现 % 和 _，但用户可以在搜索框里输它们——
// 不转义的话输一个 % 就等于「匹配全部」，看起来像查询坏了。
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "%", "\\%")
	s = strings.ReplaceAll(s, "_", "\\_")
	return s
}

// payOrderCount 满足条件的总条数
func (s *Server) payOrderCount(where string, args []any) int {
	row, err := s.App.DB.QueryRow("SELECT COUNT(*) FROM pay_orders"+where, args...)
	if err != nil {
		return 0
	}
	return intOfAny(row, "COUNT(*)")
}

// payOrderSum 已入账金额汇总（分）与笔数
//
// 只统计 PAID：未付的单不是钱。REFUNDED 也不计入——它已经退回去了。
// 两者都列出来是刻意的：运营需要看到「收了多少、退了多少」两个数，
// 只给一个净额会掩盖退款量。
//
// ## 两个退款口径为什么要分开（2026-12-07 修）
//
// 改之前这里只有一个 refunded_fen，来源是「订单状态 = REFUNDED 的金额」。
// 而退款链路当时并不存在（全仓没有一处写 REFUNDED），所以它**恒等于 0**——
// 报表在撒谎，而且没人会发现。现在两个口径都真实存在，含义不同：
//
//	refunded_fen        订单口径：这些单已被退，金额是订单实付
//	refund_approved_fen 退款单口径：审核通过时**实际批准**的金额（可能打折，
//	                    比如按未消耗折算只退一部分）
//
// 只给订单口径会掩盖「按比例只退了一部分」；只给退款单口径又看不出
// 「有几笔单彻底作废了」。运营对账要的是两个数。
func (s *Server) payOrderSum(where string, args []any) map[string]any {
	// 在既有条件上再叠加状态统计，用条件聚合一次查完（三次查询会不一致：
	// 中间可能有新单进来）
	sql := "SELECT " +
		"COALESCE(SUM(CASE WHEN status = 'PAID' THEN amount ELSE 0 END), 0) AS paid_fen, " +
		"COUNT(CASE WHEN status = 'PAID' THEN 1 END) AS paid_count, " +
		"COALESCE(SUM(CASE WHEN status = 'REFUNDED' THEN amount ELSE 0 END), 0) AS refunded_fen, " +
		"COUNT(CASE WHEN status = 'REFUNDED' THEN 1 END) AS refunded_count, " +
		"COUNT(CASE WHEN status = 'CREATED' THEN 1 END) AS pending_count, " +
		"(SELECT COALESCE(SUM(r.approved_fen), 0) FROM pay_refunds r " +
		"WHERE r.status = 'APPROVED' AND r.out_trade_no IN " +
		"(SELECT out_trade_no FROM pay_orders" + where + ")) AS refund_approved_fen " +
		"FROM pay_orders" + where
	row, err := s.App.DB.QueryRow(sql, append(append([]any{}, args...), args...)...)
	if err != nil {
		return map[string]any{"paid_fen": 0, "paid_count": 0, "refunded_fen": 0,
			"refunded_count": 0, "pending_count": 0, "refund_approved_fen": 0}
	}
	return map[string]any{
		"paid_fen":            intOfAny(row, "paid_fen"),
		"paid_count":          intOfAny(row, "paid_count"),
		"refunded_fen":        intOfAny(row, "refunded_fen"),
		"refunded_count":      intOfAny(row, "refunded_count"),
		"pending_count":       intOfAny(row, "pending_count"),
		"refund_approved_fen": intOfAny(row, "refund_approved_fen"),
	}
}
