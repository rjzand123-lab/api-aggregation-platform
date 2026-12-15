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

import "log"

// PayCreditBalance 支付到账入账（元）
//
// 本金计入普通余额（grant_part=0；充值是用户付的钱，不受赠送有效期约束）。
// 加送（2026-12-16）另记一笔：合成一条流水会让金额与订单实付对不上账。
// 加送失败不撤销本金、不返回错误——只记日志等人工补，否则会被重复入账。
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
	a.creditTopupBonus(userID, amountYuan, remark)
	return nil
}

// creditTopupBonus 充值加送：单独入一笔赠送
//
// 比例 <= 0 或金额取整后为 0 时什么都不做（不写 0 元流水）。
// 失败只记日志：调用方无法在这里失败重试——它上面那笔本金已经落库，
// 返回错误会让上层把整单标成失败，而用户的钱其实已经到账。
func (a *App) creditTopupBonus(userID int, amountYuan float64, remark string) {
	bonus := a.TopupBonusOf(amountYuan)
	if bonus <= 0 {
		return
	}
	bonusRemark := "充值加送 " + FmtMoney(a.TopupBonusPercent(), 2) + "%·" + remark
	before := a.SnapshotOf(userID)
	// ExpireDays 传 0 = 未指定，交给全局「赠送额度默认有效期」；
	// 与后台手工赠送同一口径，不在充值路径另定一套过期规则。
	meta := billingMeta{GrantPart: bonus, ExpireDays: 0}
	if err := a.billingApply(userID, bonus, "grant", bonusRemark, "pay", meta, false); err != nil {
		log.Printf("充值加送失败（本金已到账，需补送）user_id=%d bonus=%v: %v", userID, bonus, err)
		return
	}
	a.AuditWriteAfter(userID, AuditTypeGrant, bonus, before, bonusRemark, "pay", "recharge", "")
}
