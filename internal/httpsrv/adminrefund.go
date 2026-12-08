// 管理端退款审核：列表（只读）+ 审核（通过/拒绝）（2026-12-07）。
//
// ## 为什么列表与审核分成两条路由
//
// 列表页刷新时不该有副作用（与订单列表同一原则）。审核是写操作，必须带
// CSRF，因此登记为**非 ro** 路由 —— checkAdmin（adminapi.go）会对非 ro 路由
// 校验 X-CSRF-Token，GET 一律 405。
//
// ## 审核通过做了什么、没做什么
//
// 做了：退款单 PENDING→APPROVED、订单 PAID→REFUNDED、该额度批次
//
//	剩余清零并停用、写资金审计账本（操作者/金额/订单号）。
//
// 没做：**不调支付渠道退款**。实际打款要人拿订单号去渠道后台操作，
//
//	凭证与时间写在审核备注里 —— 平台 /pay/refund 从未线上验证过，
//	自动打款写错的代价是资损 + 无法撤销。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// adminRefundHandler 管理端退款路由适配器
func adminRefundHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, sess *session) {
	switch route {
	case "refund_list":
		s.adminRefundList(w, r)
	case "refund_review":
		s.adminRefundReview(w, r, sess)
	default:
		apiErr(w, "未知接口", 404)
	}
}

// adminRefundList 退款申请列表
//
// 参数：status（PENDING/APPROVED/REJECTED，空=全部）、q（订单号前缀）、page
//
// 每行都带「已消耗/可退/申请金额」与批次剩余额度：审核人要在一个界面里
// 判断「这点剩余值不值得退」，而不是再去翻额度包页面拼一遍。
func (s *Server) adminRefundList(w http.ResponseWriter, r *http.Request) {
	page := app.MaxInt(1, app.AtoiSafe(r.URL.Query().Get("page")))
	q := r.URL.Query()
	items, total, err := s.App.RefundAdminList(q.Get("status"), q.Get("q"), page, 30)
	if err != nil {
		logErr("admin_refund", r, "查询退款申请失败", err)
		apiErr(w, "查询失败", 500)
		return
	}
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		out = append(out, s.refundAdminMap(it))
	}
	pages := (total + 29) / 30
	if pages < 1 {
		pages = 1
	}
	apiOK(w, map[string]any{
		"items": out,
		"total": total,
		"page":  page,
		"pages": pages,
		"sum":   s.adminRefundSum(),
	})
}

// refundAdminMap 退款单 → 后台字段（比用户端多出批次与口径说明）
// 方法形式（而非包级函数）：违规判据要查库（用户是否被封禁）与读配置
// （违约金比例），两者都在 *Server 上，包级函数拿不到。
func (s *Server) refundAdminMap(r *app.PayRefund) map[string]any {
	if r == nil {
		return map[string]any{}
	}
	// 违规封禁口径的建议金额（2026-12-08，政策 A）：
	// 已消耗不退、未用余额扣 20% 违约金、退剩下的。
	//
	// 只作为**建议值**下发给审核界面，不自动生效：钱的事必须由人拍板
	// （与 refund_review.go「代码不替人决定金额」的既有原则一致）。
	// 判据见 app.RefundIsViolationBan：用户当前被封禁，或审核备注里写了违规。
	violation := r.Status == app.RefundStatusPending &&
		s.App.RefundIsViolationBan(r.UserID, r.AuditRemark)
	pct := 0
	netFen, penaltyFen := r.RefundableFen, 0
	if violation {
		pct = s.App.RefundViolationPct()
		netFen, penaltyFen = app.RefundViolationNetFen(r.RefundableFen, pct)
	}
	return map[string]any{
		"id":             r.ID,
		"violation_ban":  violation,
		"violation_pct":  pct,
		"violation_fen":  penaltyFen,
		"suggest_fen":    netFen,
		"out_trade_no":   r.OutTradeNo,
		"user_id":        r.UserID,
		"username":       r.Username,
		"subject":        r.Subject,
		"order_status":   r.OrderStatus,
		"batch_id":       r.BatchID,
		"batch_limit":    r.BatchLimit,
		"batch_used":     r.BatchUsed,
		"batch_remain":   r.BatchRemain,
		"batch_expire":   r.BatchExpire,
		"batch_disabled": r.BatchOn == 0,
		"paid_fen":       r.PaidFen,
		"request_fen":    r.RequestFen,
		"consumed_fen":   r.ConsumedFen,
		"refundable_fen": r.RefundableFen,
		"approved_fen":   r.ApprovedFen,
		"used_ppm":       r.UsedPPM,
		"reason":         r.Reason,
		"status":         r.Status,
		"status_text":    refundStatusTextOf(r.Status),
		"calc_state":     r.CalcState,
		"calc_note":      r.CalcNote,
		"need_manual":    r.CalcState != app.RefundCalcOK,
		"auditor":        r.Auditor,
		"audit_remark":   r.AuditRemark,
		"reviewed_at":    r.ReviewedAt,
		"created_at":     r.CreatedAt,
	}
}

// adminRefundSum 顶部汇总：待审笔数 + 待审申请金额 + 已通过金额
//
// 「待审申请金额」按用户申请的可退金额累加（不是订单金额）：运营关心的是
// 「批复这批大概要出多少钱」。已通过金额只统计 APPROVED 的 approved_fen，
// 与订单列表的「已退款」（订单口径）互补，两者含义在页面上分行写清。
func (s *Server) adminRefundSum() map[string]any {
	row, err := s.App.DB.QueryRow(
		"SELECT COUNT(CASE WHEN status = 'PENDING' THEN 1 END) AS pending_count, " +
			"COALESCE(SUM(CASE WHEN status = 'PENDING' THEN refundable_fen ELSE 0 END), 0) AS pending_fen, " +
			"COUNT(CASE WHEN status = 'APPROVED' THEN 1 END) AS approved_count, " +
			"COALESCE(SUM(CASE WHEN status = 'APPROVED' THEN approved_fen ELSE 0 END), 0) AS approved_fen " +
			"FROM pay_refunds")
	if err != nil || row == nil {
		return map[string]any{"pending_count": 0, "pending_fen": 0, "approved_count": 0, "approved_fen": 0}
	}
	return map[string]any{
		"pending_count":  intOfAny(row, "pending_count"),
		"pending_fen":    intOfAny(row, "pending_fen"),
		"approved_count": intOfAny(row, "approved_count"),
		"approved_fen":   intOfAny(row, "approved_fen"),
	}
}

// adminRefundReview 审核一笔退款申请
//
// body: { id, approve: 1|0, amount_fen(通过时可选，空=用服务端算出的可退金额), remark }
//
// 二次校验 CSRF 由 adminapi.go 的 checkAdmin 统一做（本路由未登记 ro，
// 所以 GET 405 + 写必须带 X-CSRF-Token）；这里再做一次**业务级**确认：
// 拒绝必须给原因、未关联批次的申请必须人工填金额 —— 两者都是「宁可拒绝
// 也不放过」的那一类判断，不能靠前端按钮的 disable 状态来保证。
func (s *Server) adminRefundReview(w http.ResponseWriter, r *http.Request, sess *session) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求格式错误", 400)
		return
	}
	id := appInt(body, "id")
	if id <= 0 {
		apiErr(w, "缺少退款单 id", 400)
		return
	}
	approve := appInt(body, "approve") == 1
	remark := strings.TrimSpace(strOf(body, "remark"))
	if !approve && remark == "" {
		apiErr(w, "拒绝时必须填写原因", 400)
		return
	}
	rf, err := s.App.PayRefundReview(int64(id), approve, appInt(body, "amount_fen"), adminOperator(sess), remark)
	if err != nil {
		s.writeRefundErr(w, r, "审核失败", err)
		return
	}
	apiOK(w, map[string]any{"refund": s.refundAdminMap(rf)})
}

// adminOperator 审核人标识（管理员名，取不到时回落 admin）
//
// 与 contribOperator 同一口径，但独立一份：退款审核的操作者会写进
// 资金审计账本的 operator 列，将来若要按人追责，这一列不能是空。
func adminOperator(sess *session) string {
	if sess != nil && strings.TrimSpace(sess.Name) != "" {
		return sess.Name
	}
	return "admin"
}
