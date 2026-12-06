// 在线支付到账入账（2026-12-03）。
//
// 为什么不复用 BalanceAdjust：它写出的流水类型是 adjust（管理员调整），
// 而支付到账在账务语义上属于 recharge（充值）。两者在报表里必须分开——
// 「管理员手工调整」与「用户真金白银充进来」混在一起，对账时分不清。
//
// 因此本文件直接走 billingApply（余额变动内核），只把 type 定成 recharge，
// 并补上资金审计账本，行为与 BalanceAdjustPart 完全对齐（只是类型不同）。
//
// 调用前提：调用方必须已经完成幂等判定（见 paystate.go 的 settlePaidOrder），
// 本函数**不做任何幂等保护**，重复调用会重复加钱。
//
// 返回 error（2026-12-06）：旧实现无返回值，于是余额一行都没写进去时
// 调用方也无从知晓，继续把订单标成「已发货」。资金路径必须能感知失败。
package app

// PayCreditBalance 支付到账入账（元）
//
// amountYuan 是已从「分」换算好的金额；remark 里带订单号便于对账。
// 入账全部计入普通余额（grant_part=0）：充值是用户付的钱，不属于赠送，
// 不该受赠送有效期约束。
func (a *App) PayCreditBalance(userID int, amountYuan float64, remark string) error {
	if userID <= 0 || amountYuan <= 0 {
		return payUserErr("入账参数不合法")
	}
	// 审计快照必须在入账前读（入账后 before 就等于 after 了）
	before := a.SnapshotOf(userID)
	if err := a.billingApply(userID, amountYuan, "recharge", remark, "pay", billingMeta{}, false); err != nil {
		return err
	}
	a.AuditWriteAfter(userID, AuditTypeRecharge, amountYuan, before,
		remark, "pay", "recharge", "")
	return nil
}
