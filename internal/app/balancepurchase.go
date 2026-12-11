// 充值余额直接购买额度包（2026-12-08）。
//
// ## 需求原话
//
// 「新增一个功能，用户可以直接使用充值余额去购买额度包，记住是充值余额」
//
// 三个口径由需求方逐条拍板（A/A/A）：
//
//	范围  四个档位的预设包 + 自定义额度包都能用余额买
//	扣谁  只扣「充值余额」（balance - granted_balance），赠送额一分不动
//	不够  买不了，页面写清还差多少并给去充值的入口
//
// ## 为什么不能用 billingApply
//
// billingApply 的扣减口径是「先扣赠送、不足再扣充值」。那是对的（赠送额
// 有有效期，先用掉对用户有利），但与本需求正好相反：赠送额是平台白送的，
// 不能拿来买包。所以这里另写一条只动 balance、不动 granted_balance 的
// 扣减，判据落在 SQL 条件里（见 balancepurchase_debit.go）。
//
// ## 钱与货为什么不是一个事务
//
// 事务只做两件事：扣余额 + 落一条 PAID 订单。发货（发额度包 / 月卡）走
// 与在线支付**完全相同**的 deliverPaidOrderGuarded，在提交之后执行。
//
// 这不是偷懒：发货函数用的是 a.DB（另一条连接），塞进事务里等于跨连接写，
// 一旦提交顺序出错就是「钱扣了、货没发」且没有痕迹。放在提交之后反而有
// 现成的补救通道——进程若在中间崩掉，订单停在「PAID + 未发货」，
// 会被 paydeliver_recover.go 的定时任务捞回来（它扫的正是这个组合）。
//
// 建单与幂等的实现见 balancepurchase_order.go。
package app

// 支付方式（pay_orders.pay_method）
//
// 空串与历史数据一致（历史订单全部是在线支付），不新建一种 online 值：
// 存量单该列是空串，写 online 会让「按支付方式筛选」出现两种同义值。
const (
	// PayMethodOnline 在线支付（跳平台收银台），即 pay_method = 空串
	PayMethodOnline = ""
	// PayMethodBalance 充值余额直接支付：不经过支付平台，当场扣款当场发货
	PayMethodBalance = "balance"
)

// BalancePurchaseResult 一次余额购买的结果
type BalancePurchaseResult struct {
	Order     *PayOrder
	AmountFen int
	// BalanceAfter 扣完后的总余额（元）
	BalanceAfter float64
	// TopupAfter 扣完后的充值余额（元）——页面用它更新「还能买多少」
	TopupAfter float64
	// Duplicated 本次是幂等命中（该幂等键已经买过），钱没有再扣一次
	Duplicated bool
}

// balanceBuyableKind 能用余额购买的商品类型
//
// 只认额度包与档位月卡。topup（余额充值）必须排除：用余额买余额是
// 「把左口袋的钱放进右口袋」，既没有意义，也会把退款链路搅乱
// （退款时该退回余额还是退回支付渠道，两套都说不通）。
func balanceBuyableKind(kind string) bool {
	return kind == ProductKindQuota || kind == ProductKindTier
}

// topupShortErr 「充值余额不够」的可展示错误（带差额，前端直接显示）
//
// 这句话是用户决策的唯一依据（差多少、去哪儿补），数字必须由服务端算：
// 前端自己算会与真实扣款不一致，而用户正是拿它去决定充多少钱。
func topupShortErr(need, have float64) error {
	diff := roundTo(need-have, 6)
	if diff < 0 {
		diff = 0
	}
	return payUserErr("充值余额不足：需要 " + FmtMoney(need, 2) + " 元，当前充值余额 " +
		FmtMoney(have, 2) + " 元，还差 " + FmtMoney(diff, 2) + " 元")
}

// BuyProductWithBalance 用充值余额买一个预设商品（额度包 / 档位月卡）
//
// idem 是客户端生成的幂等键（同一笔购买重试时必须传同一个值）。
func (a *App) BuyProductWithBalance(userID, productID int, idem string) (*BalancePurchaseResult, error) {
	if userID <= 0 {
		return nil, payUserErr("未登录")
	}
	p, err := a.ProductByID(productID)
	if err != nil {
		return nil, err
	}
	if p == nil || p.Enabled != 1 {
		return nil, ErrProductGone
	}
	if !balanceBuyableKind(p.Kind) {
		return nil, payUserErr("余额充值不能用余额支付，请选择在线支付")
	}
	// 幂等先查、库存后扣：反过来的话「重试一次」会白占一份库存
	if r := a.balancePurchaseByIdem(userID, idem); r != nil {
		return r, nil
	}
	affected, err := a.ProductTakeStock(p.ID)
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, ErrProductSoldOut
	}
	order, err := a.createBalancePaidOrder(userID, a.ProductPriceFor(userID, p), p.Name,
		Itoa(p.ID), productSnapshotOf(p), idem)
	if err != nil {
		// 钱没扣成（或事务回滚）：刚占的库存必须还回去，否则一份货永久卡死
		a.ProductReturnStock(p.ID)
		return nil, err
	}
	return a.finishBalancePurchase(order, false), nil
}

// BuyCustomQuotaWithBalance 用充值余额买一份自定义额度包
//
// 金额与额度都由用户填，所以**必须在服务端按同一套公式重算**（见
// plancustom.go）：前端传来的 token 只用于展示，不能作为发货依据。
func (a *App) BuyCustomQuotaWithBalance(userID, amountFen int, tokens int64,
	tierMask int, version, idem string) (*BalancePurchaseResult, error) {
	if userID <= 0 {
		return nil, payUserErr("未登录")
	}
	if !CustomTierValid(tierMask) {
		return nil, ErrCustomTier
	}
	version, ok := CustomVersionValid(version)
	if !ok {
		return nil, ErrCustomVersion
	}
	// 自定义单的货全写在快照列里，没有商品行可回查：缺列（迁移窗口）时
	// 必须拒绝，否则会发出一份「按充值兜底」的余额，与用户买的东西不符。
	if !a.payOrderCols().hasSnapshot {
		return nil, payUserErr("自定义额度包暂不可用，请稍后重试")
	}
	if r := a.balancePurchaseByIdem(userID, idem); r != nil {
		return r, nil
	}
	userTier := a.userTierLevel(userID)
	var q CustomQuote
	if tokens > 0 {
		q, ok = CustomQuoteByTokens(tokens, tierMask, userTier, version)
	} else {
		q, ok = CustomQuoteByPay(amountFen, tierMask, userTier, version)
	}
	if !ok {
		return nil, ErrCustomAmount
	}
	snap := &productSnapshot{
		Kind:       ProductKindQuota,
		TierMask:   tierMask,
		TokenLimit: q.Tokens,
		// 与在售额度包一致：不过期（商品表里 quota 的 expire_days 都是 0）
		ExpireDays: 0,
		// 版本必须进快照（2026-12-11）：发货重建的 Product 没有 Remark，
		// 批次备注里的版本标记由它回填——不记版本，自定义谷价/均衡包
		// 发货后峰时约束失效（见 newCustomQuotaOrder 的同一注释）。
		Version: version,
	}
	order, err := a.createBalancePaidOrder(userID, q.PayFen,
		customQuotaSubject(q.PayFen, tierMask, version), "", snap, idem)
	if err != nil {
		return nil, err
	}
	return a.finishBalancePurchase(order, false), nil
}

// finishBalancePurchase 提交之后：发货 + 组装返回值
func (a *App) finishBalancePurchase(order *PayOrder, duplicated bool) *BalancePurchaseResult {
	// 发货走与在线支付**完全同一条**入口（认领 → 唯一记录 → 发货）：
	// 另写一套发货逻辑，两条路径的幂等判据迟早会分叉。
	a.deliverPaidOrderGuarded(order)
	w := a.BillingWallet(order.UserID)
	return &BalancePurchaseResult{
		Order:        order,
		AmountFen:    order.Amount,
		BalanceAfter: w.Balance,
		TopupAfter:   w.ToppedUp,
		Duplicated:   duplicated,
	}
}
