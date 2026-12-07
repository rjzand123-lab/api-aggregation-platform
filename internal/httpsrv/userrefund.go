// 用户端退款：申请 + 我的退款申请（2026-12-07）。
//
// ## 只有两条路由
//
//	user_refund_apply  POST  提交申请（写库 + 审计，**不动钱**）
//	user_refunds       GET   我提交过的申请与审核结果
//
// ## 安全边界
//
//   - 归属写进 SQL（WHERE user_id = ?），且申请时校验订单归属
//     —— 别人的单号在本接口里与「不存在」不可区分（见 refund_apply.go）
//   - 申请路由登记为写路由（不带 ro）：GET 一律 405，杜绝「一个 img 标签
//     就替登录用户提交退款申请」这类 CSRF
//   - 金额全部由服务端算，body 里的 request_fen 只用来**收窄**上限
package httpsrv

import (
	"errors"
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// userRefundHandler 用户端退款路由适配器（两条路由共用）
func userRefundHandler(s *Server, w http.ResponseWriter, r *http.Request, route string, _ *session, user map[string]any) {
	uid := appInt(user, "id")
	switch route {
	case "user_refunds":
		s.userRefundList(w, r, uid)
	case "user_refund_apply":
		s.userRefundApply(w, r, uid)
	default:
		apiErr(w, "未知接口", 404)
	}
}

// userRefundList 我的退款申请（分页，页长与钱包流水/订单一致 = 20）
func (s *Server) userRefundList(w http.ResponseWriter, r *http.Request, uid int) {
	page := app.MaxInt(1, app.AtoiSafe(r.URL.Query().Get("page")))
	items, total, err := s.App.RefundListForUser(uid, page, 20)
	if err != nil {
		logErr("user_refund", r, "查询退款申请失败", err)
		apiErr(w, "查询失败", 500)
		return
	}
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		out = append(out, refundUserMap(it))
	}
	pages := (total + 19) / 20
	if pages < 1 {
		pages = 1
	}
	apiOK(w, map[string]any{"items": out, "total": total, "page": page, "pages": pages})
}

// userRefundApply 提交退款申请
//
// body: { out_trade_no, reason, request_fen(可选，分) }
//
// 重复提交（已有待审/已通过）返回**已有那条**并带 duplicated=true，
// 前端据此提示「已提交过」而不是报错 —— 幂等对用户必须是无感的。
func (s *Server) userRefundApply(w http.ResponseWriter, r *http.Request, uid int) {
	body, err := decodeJSONBody(r)
	if err != nil {
		apiErr(w, "请求格式错误", 400)
		return
	}
	no := strOf(body, "out_trade_no")
	rf, created, err := s.App.PayRefundApply(uid, no, strOf(body, "reason"), appInt(body, "request_fen"))
	if err != nil {
		s.writeRefundErr(w, r, "提交失败", err)
		return
	}
	apiOK(w, map[string]any{
		"duplicated": !created,
		"refund":     refundUserMap(rf),
	})
}

// refundUserMap 退款单 → 用户可见字段
//
// 刻意不下发 calc_note / auditor / 批次 id：前者是内部口径说明（含「脏数据」
// 这类措辞），后两者是后台信息。用户需要知道的是「状态、申请多少、算出来
// 能退多少、为什么被拒」。
func refundUserMap(r *app.PayRefund) map[string]any {
	if r == nil {
		return map[string]any{}
	}
	return map[string]any{
		"id":             r.ID,
		"out_trade_no":   r.OutTradeNo,
		"paid_fen":       r.PaidFen,
		"request_fen":    r.RequestFen,
		"consumed_fen":   r.ConsumedFen,
		"refundable_fen": r.RefundableFen,
		"approved_fen":   r.ApprovedFen,
		"status":         r.Status,
		"status_text":    refundStatusTextOf(r.Status),
		"reason":         r.Reason,
		"audit_remark":   r.AuditRemark,
		"reviewed_at":    r.ReviewedAt,
		"created_at":     r.CreatedAt,
	}
}

// refundStatusTextOf 退款单状态 → 用户能看懂的话
func refundStatusTextOf(status string) string {
	switch status {
	case app.RefundStatusPending:
		return "审核中"
	case app.RefundStatusApproved:
		return "已通过"
	case app.RefundStatusRejected:
		return "已拒绝"
	}
	return status
}

// writeRefundErr 退款接口的统一错误出口
//
// 业务错误（可退金额为 0 / 状态不允许 / 需人工核定金额）的文案是我们自己
// 写的，原样回显；其余错误折叠成通用提示，原因只进日志。
// 与 writeProductErr 同一口径。
func (s *Server) writeRefundErr(w http.ResponseWriter, r *http.Request, fallback string, err error) {
	var ue *app.PayUserError
	if errors.As(err, &ue) {
		apiErr(w, ue.Msg, 400)
		return
	}
	if errors.Is(err, app.ErrRefundNotFound) {
		apiErr(w, "退款申请不存在", 400)
		return
	}
	logErr("refund", r, fallback, err)
	apiErr(w, fallback, 500)
}

// attachRefundState 给订单列表补上「这笔单的退款状态」
//
// ## 为什么单独一次查询而不是 JOIN 进订单列表
//
// 订单列表是用户最常刷的页面，而退款申请是极低频数据：JOIN 会让每次翻页都
// 带上退款表的读。这里只在**本页确实有订单**时多查一次，且只查本页的单号
// （IN 里最多 20 个），代价可忽略。
//
// 同一订单可能有多条申请（被拒后重新申请），这里取**最后一条**：
// 用户要看的是「现在是什么状态」，历史申请由 user_refunds 页面自己列。
func (s *Server) attachRefundState(uid int, items []map[string]any) {
	if len(items) == 0 || uid <= 0 {
		return
	}
	nos := make([]string, 0, len(items))
	args := make([]any, 0, len(items)+1)
	args = append(args, uid)
	for _, it := range items {
		no := strOf(it, "out_trade_no")
		if no == "" {
			continue
		}
		nos = append(nos, "?")
		args = append(args, no)
	}
	if len(nos) == 0 {
		return
	}
	sql := "SELECT out_trade_no, status, refundable_fen, approved_fen, audit_remark " +
		"FROM pay_refunds WHERE user_id = ? AND out_trade_no IN (" + strings.Join(nos, ",") + ") ORDER BY id ASC"
	rows, err := s.App.DB.Query(sql, args...)
	if err != nil {
		// 退款表还没建（迁移未跑）时不阻断订单列表：订单本身仍然可看
		return
	}
	last := make(map[string]map[string]any, len(rows))
	for _, row := range rows {
		last[strOf(row, "out_trade_no")] = row
	}
	for _, it := range items {
		st := ""
		if row := last[strOf(it, "out_trade_no")]; row != nil {
			st = strOf(row, "status")
			it["refund_status"] = st
			it["refund_status_text"] = refundStatusTextOf(st)
			it["refund_refundable_fen"] = intOfAny(row, "refundable_fen")
			it["refund_approved_fen"] = intOfAny(row, "approved_fen")
			it["refund_remark"] = strOf(row, "audit_remark")
		}
		// 能不能申请：已支付 && 没有待审/已通过的申请。
		// **被拒绝的可以再申请**（见 refund_apply.go 的幂等键设计）——
		// 一刀切「拒过就不能再提」等于把订单锁死，政策调整后用户无处申诉。
		it["can_refund"] = strOf(it, "status") == app.PayStatusPaid &&
			(st == "" || st == app.RefundStatusRejected)
	}
}
