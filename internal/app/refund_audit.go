// 退款审计（2026-12-07 从 refund_review.go 拆出）。
//
// 拆分理由：审核流程（状态机 + 事务 + 上限校验）与「审计怎么写」是两件事，
// 放一起会破 200 行目标线；改审计口径的人不该顺手动到审批事务。
package app

// auditRefundApproved 写一条「退款通过」的资金事件
//
// amount 记负数（钱流出平台），与「入账正 / 扣减负」的账本口径一致。
// 金额计算全程整数分，只有写入 decimal(12,6) 的元列时做一次除 100 ——
// 与 creditOrderToBalance 跨同一个边界时同一写法，不构成第二套口径。
func (a *App) auditRefundApproved(r *PayRefund, amountFen int, auditor, remark string) {
	snap := a.SnapshotOf(r.UserID)
	a.AuditWrite(AuditEvent{
		UserID: r.UserID,
		Type:   AuditTypeRefund,
		Amount: -float64(amountFen) / 100,
		Before: snap,
		After:  snap,
		Remark: "退款通过 " + r.OutTradeNo + " 退 " + fenYuan(amountFen) +
			" 元（线下/渠道后台手动退）；" + remark,
		Operator: auditor,
		RefType:  "pay_refund",
		RefID:    Itoa64(r.ID),
	})
}
