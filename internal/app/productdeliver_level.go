// 商品发货后的「用户等级」与「余额入账」（2026-12-05 从 productdeliver.go 拆出）。
//
// ## 为什么单独成文件
//
// productdeliver.go 一度加上 promoteToPaid 后越过 240 行死线。拆分依据是职责：
// 那边回答「发什么货」（按 kind 分支），本文件回答「发货之后用户状态怎么变」
// （等级、余额、备注格式）。
//
// ## 2026-12-05 方案 A 定稿：发货**不再自动提等级**
//
// 曾实现过「买任何付费商品就把用户提为付费（promoteToPaid）」，目的是让
// 充值的钱能用出去。方案 A 推翻了它：需求明确要求「每天送的用完了就自动停，
// 即便充钱也不行，必须要把开关打开继续扣余额才行」。
//
// 解除「用完即停」的唯一途径是密钥上的 grant_exhaust_action 开关。
// 提等级还会顺带放宽建密钥的档位上限（resolveKeyCreatePerms），
// 等于给用户一条绕过「只有免费包 → 锁初级档」的路，因此一并去掉。
package app

// grantExpireAt 有效期天数 → 到期时间串
//
// 0（或负数）= 永不过期，返回空串：Grant.ExpireAt 的约定是「空 = 永不过期」，
// 落库时 AddBatch 会把空串写成 NULL（见 usergrant/store_part2.go）。
// 格式必须与 Grant.ExpireAt 的注释一致（站内时区 YYYY-MM-DD HH:MM:SS），
// 用 a.Now() 而不是 time.Now()：服务器时区与站点时区不一致时，
// 到期日会整体偏移一天，用户看到的「30 天」实际只有 29 天。
func (a *App) grantExpireAt(days int) string {
	if days <= 0 {
		return ""
	}
	return a.Now().AddDate(0, 0, days).Format("2006-01-02 15:04:05")
}

// grantRemarkOf 额度包备注（含订单号，便于对账）
//
// 商品 id 为 0 时说明这是**自定义额度包**（没有商品行，见 plan_custom_order.go）。
// 此时不能写「购买商品#0」——退款对账要靠「购买商品#<id>」回查商品，
// 而 #0 会让回填逻辑把这类批次误当成「认不出商品」的脏数据。
//
// ## 版本标记必须写进批次备注（2026-12-11 修复存量缺陷）
//
// 扣减侧的峰时约束（usergrant 的 PeakMode / PeakCapped）读的是**批次备注**。
// 此前这里只写「订单 X 购买商品#N「商品名」」，从不写版本标记 → 均衡版
// 的「峰时最多用一半」在线上从未生效过（实测 user_extra_grant_batches
// 里 0 条含标记）。现在把版本标记拼进备注，判据才有数据可读。
//
// 同一批次可能被退款回填/重放逻辑重建（见 grantbatch 相关），它们复用的
// 也是本函数，所以收敛在一处即可保证全链路一致。
func (a *App) grantRemarkOf(order *PayOrder, p *Product) string {
	base := "订单 " + order.OutTradeNo
	if p.ID <= 0 {
		base += " 自定义额度包「" + p.Name + "」"
	} else {
		base += " 购买商品#" + Itoa(p.ID) + "「" + p.Name + "」"
	}
	// 版本标记放在商品名之后、截断必须保住它：TruncRunes 从头部截，
	// 标记放尾部会被截掉，判据就失效了。所以先按「预留标记长度」截主体，
	// 再拼标记，保证标记永远在 200 字内。
	mark := PlanVersionMark(p)
	if mark == "" {
		return TruncRunes(base, 200)
	}
	const headRoom = 24 // “·谷价版” ≤ 5 字 + 1 分隔符，24 字足够把「订单号+商品名」留全
	return TruncRunes(base, 200-headRoom) + "·" + mark
}

// creditOrderToBalance 把订单金额全额充进余额（分 → 元）
//
// PayCreditBalance 内部走 billingApply 写流水与资金审计账本、并正确处理
// 赠送批次结算——不自己拼 UPDATE users 就是为了不绕过这些。用它而不是
// BalanceAdjust：后者把流水写成 adjust（管理员调整），充值混进调整统计
// 会让对账时分不清「哪些是人工动的」。
//
// 返回 error（2026-12-06）：入账失败必须能传回发货分支，否则订单会被
// 标成「已发货」而用户余额一分没加（钱收了、货没发，且无任何痕迹）。
func (a *App) creditOrderToBalance(order *PayOrder) error {
	return a.PayCreditBalance(order.UserID, float64(order.Amount)/100,
		"在线支付充值 "+order.OutTradeNo)
}
