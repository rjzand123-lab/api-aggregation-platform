// 用户端「申请退款」：只落库 + 写审计，**不动钱**（2026-12-07）。
//
// ## 为什么不在这里退钱
//
// 退款政策刚定、渠道退款的调用方式还没接（平台 /pay/refund 从未被调用过）。
// 自动退钱的代码一旦写错就是资损，而它写对的前提是「先有人审核」。
// 所以本文件只做三件事：校验、服务端自己算金额、幂等落库。
//
// ## 为什么金额必须服务端算
//
// 前端传来的任何数字都不可信（改个 body 就能申请 9999 元）。
// 已消耗金额按**该订单买到的那一份额度批次**的已用比例折算（口径见
// refund_calc.go 文件头），推导过程只依赖库里的初始值与已用值。
//
// ## 幂等
//
// 「同一订单重复申请返回已有申请」由两步保证：
//
//	① 先查该订单是否已有 PENDING/APPROVED 的申请 → 有就直接返回它
//	② 并发下两次都查不到时，两张单会算出**同一个幂等键**（refund:<单号>#<gen>），
//	   由 pay_refunds.uk_idem 唯一索引裁决，输的一方读回赢的那一行返回
//
// 因此重复点击 / 网络重试 / 并发提交都只会有一行 PENDING。
package app

import (
	"errors"
	"log"
	"strings"
)

// refundInsertSQL 插入退款单（14 个占位符，与下方 args 顺序逐一对齐）
const refundInsertSQL = "INSERT INTO pay_refunds " +
	"(idem_key, out_trade_no, user_id, batch_id, paid_fen, request_fen, " +
	"consumed_fen, refundable_fen, approved_fen, used_ppm, " +
	"reason, status, calc_state, calc_note) " +
	"VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)"

// PayRefundApply 提交一笔退款申请
//
// 返回 (退款单, 是否新建, 错误)。已经是待审/已通过时返回**已有那一条**
// 且 created=false —— 前端据此提示「已提交过，请等待审核」而不是报错。
//
// requestFen 是用户希望的退款金额（0 = 按可退金额全额申请）。它只用来
// **收窄**上限，绝不会把可退金额放大：超过可退金额直接拒绝并给出可退数。
func (a *App) PayRefundApply(userID int, outTradeNo, reason string, requestFen int) (*PayRefund, bool, error) {
	outTradeNo = strings.TrimSpace(outTradeNo)
	if userID <= 0 {
		return nil, false, payUserErr("未登录")
	}
	if outTradeNo == "" || len(outTradeNo) > 64 {
		return nil, false, payUserErr("订单号不合法")
	}
	order, err := a.PayOrderByNo(outTradeNo)
	if err != nil {
		return nil, false, errors.New("订单查询失败")
	}
	// 归属写进判断：查不到与不是自己的，对外文案必须一模一样，
	// 否则等于给了「这个单号存在」的探测口。
	if order == nil || order.UserID != userID {
		return nil, false, payUserErr("订单不存在")
	}
	if order.Status != PayStatusPaid {
		if hint := refundOrderStatusHint(order.Status); hint != "" {
			return nil, false, payUserErr(hint)
		}
		return nil, false, payUserErr("只有已支付的订单可以申请退款")
	}
	if existing := a.refundActiveOf(outTradeNo); existing != nil {
		return existing, false, nil
	}

	refund := a.newRefundDraft(order, reason, requestFen)
	if refund.RequestFen > refund.RefundableFen {
		return nil, false, payUserErr("申请金额超过可退金额（可退 " +
			fenYuan(refund.RefundableFen) + " 元，已消耗 " + fenYuan(refund.ConsumedFen) + " 元）")
	}
	row, created, err := a.insertRefund(refund)
	if err != nil {
		return nil, false, err
	}
	if !created {
		return row, false, nil
	}
	a.auditRefundApply(row)
	return row, true, nil
}

// newRefundDraft 组装一条待插入的退款单（金额全部由服务端算）
//
// 单独成函数是为了让「算钱」的那几行能一眼看全：金额来源只有三处——
// 订单（实付）、批次（已用/上限）、公式（refund_calc.go），没有第四处。
func (a *App) newRefundDraft(order *PayOrder, reason string, requestFen int) *PayRefund {
	// 实付优先：平台可能按通道加附加费，退款上限必须按用户实际付出的钱算
	paidFen := order.PayAmount
	if paidFen <= 0 {
		paidFen = order.Amount
	}
	if requestFen < 0 {
		requestFen = 0
	}
	r := &PayRefund{
		OutTradeNo: order.OutTradeNo,
		UserID:     order.UserID,
		PaidFen:    paidFen,
		Reason:     truncRunes(strings.TrimSpace(reason), 200),
		Status:     RefundStatusPending,
	}
	batch := a.RefundBatchByOrder(order.UserID, order.OutTradeNo)
	if batch != nil && batch.ID > 0 {
		r.BatchID = batch.ID
	}
	refundable, consumed, ppm, ok := RefundRefundableFen(paidFen, requestFen, batch)
	if ok {
		r.RefundableFen, r.ConsumedFen, r.UsedPPM = refundable, consumed, ppm
		r.RequestFen = refundable
		r.CalcState = RefundCalcOK
		r.CalcNote = refundCalcNote(ppm)
		return r
	}
	// 算不出来：不是「按 0 消耗退全额」，而是「没有人知道该退多少」。
	// 金额留给审核人填（审核时必须显式给数），这里只把上限摆出来。
	r.RefundableFen = paidFen
	r.RequestFen = paidFen
	r.CalcState = RefundCalcNoBatch
	if batch != nil {
		// 有批次但上限是 0（脏数据）：账实不符，必须留痕
		log.Printf("refund: 批次 token_limit=0 无法折算 user=%d out_trade_no=%s batch=%d，转人工核定",
			order.UserID, order.OutTradeNo, batch.ID)
		r.CalcNote = "额度批次上限为 0（脏数据），已消耗金额无法折算，需人工核定"
	} else {
		r.CalcNote = "无法自动关联额度批次（充值/档位包或历史批次未回填订单号），需人工核定"
	}
	return r
}

// insertRefund 插入退款单（幂等）
//
// 唯一键冲突（1062）说明同时有另一个请求抢到了同一订单的同一代幂等键：
// 读回那一行返回给调用方，行为与「先查已有」完全一致。
func (a *App) insertRefund(r *PayRefund) (*PayRefund, bool, error) {
	r.IdemKey = refundIdemKey(r.OutTradeNo, a.refundCountOf(r.OutTradeNo))
	if _, _, err := a.DB.Exec(refundInsertSQL,
		r.IdemKey, r.OutTradeNo, r.UserID, r.BatchID, r.PaidFen, r.RequestFen,
		r.ConsumedFen, r.RefundableFen, 0, r.UsedPPM,
		r.Reason, r.Status, r.CalcState, truncRunes(r.CalcNote, 200)); err != nil {
		if isDuplicateRowErr(err) {
			if row := a.refundActiveOf(r.OutTradeNo); row != nil {
				return row, false, nil
			}
			return nil, false, payUserErr("该订单已有退款申请，请勿重复提交")
		}
		log.Printf("refund: 写退款申请失败 out_trade_no=%s user=%d: %v", r.OutTradeNo, r.UserID, err)
		return nil, false, errors.New("提交失败，请稍后重试")
	}
	if row := a.refundActiveOf(r.OutTradeNo); row != nil {
		*r = *row
		return row, true, nil
	}
	return r, true, nil
}

// auditRefundApply 写一条「申请退款」审计事件
//
// 走 balance_audit_logs 而不是只靠 pay_refunds 一行：账本是长期保留的
// 资金事件流水（见 auditschema.go），申请是「有金额后果的事件」的起点，
// 事后排查「这笔单什么时候开始有争议」时，账本比业务表更早被翻到。
// amount=0：申请本身不动钱，真正动钱的是审核通过那一步。
func (a *App) auditRefundApply(r *PayRefund) {
	snap := a.SnapshotOf(r.UserID)
	a.AuditWrite(AuditEvent{
		UserID: r.UserID,
		Type:   AuditTypeRefundApply,
		Amount: 0,
		Before: snap,
		After:  snap,
		Remark: "申请退款 " + r.OutTradeNo + " 实付 " + fenYuan(r.PaidFen) +
			" 元，可退 " + fenYuan(r.RefundableFen) + " 元",
		Operator: "user",
		RefType:  "pay_refund",
		RefID:    itoa64(r.ID),
	})
}
