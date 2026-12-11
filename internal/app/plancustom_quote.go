// 自定义额度包的报价结构（2026-12-08 从 plancustom.go 拆出）。
//
// 拆分理由：plancustom.go 加完注释后 250 行，超 240 死线。拆的依据是职责：
// 那边算「金额 ↔ 额度」的**纯换算**（CustomTokensForPay / CustomPayForTokens），
// 本文件只负责把它们包成**对外报价结构**（下单与预览共用）。
//
// 两者改动频率不同：换算公式几乎不动，报价字段会随页面需求增删。
// 混在一起时，加一个展示字段就要碰公式文件，review 时容易看漏算式的变化。
package app

// CustomQuote 一次自定义额度包的完整报价（下单与预览共用）
//
// ## 为什么预览也走这个结构
//
// 用户填金额时页面要立刻显示「能拿到多少 token」，填 token 时显示
// 「要付多少钱」。若前端自己算一遍，就必然出现「页面显示 A、下单扣 B」——
// 那正是本项目历史上反复出现的漂移（见 planpricing.go 文件头）。
//
// 但本函数是纯计算（不查库），所以前端可以用同一套参数本地算即时预览，
// 服务端在下单时再算一次作为权威值；两边公式同源，结果必然一致。
type CustomQuote struct {
	// TierMask 买的是哪一档
	TierMask int
	// PayFen 用户实付（分，已含跨档倍率）
	PayFen int
	// BaseFen 折合基准价（分，不含跨档倍率）
	BaseFen int
	// Tokens 应得额度（token 数）
	Tokens int64
	// TierMultiplier 该档倍率（0.55 / 0.65 / 0.80 / 0.90）
	TierMultiplier float64
	// CrossTierFactor 买这一档的跨档倍率
	//
	// ## 2026-12-08 起恒为 1
	//
	// 商品定价不再按用户档位加价（见 productprice.go 的撤销说明）。
	// 字段保留是因为页面会显示「按 ×N 计价」，删字段要动前端渲染；
	// 而恒为 1 时前端那条提示自然不显示（判据是 f > 1），正是想要的效果。
	CrossTierFactor float64
	// Version 商品版本（"" 或 "100" = 标准版 / "50" = 均衡版）
	//
	// 回填进报价是为了让下单快照能记下「这一单按哪版标定」——
	// 发货侧只认快照，不认当前货架状态（货架随时可能改）。
	Version string
}

// CustomQuoteByPay 按「我要付多少钱」报价
func CustomQuoteByPay(payFen, tierMask, userTier int, version string) (CustomQuote, bool) {
	if payFen < CustomMinFen() || payFen > CustomMaxFen() {
		return CustomQuote{}, false
	}
	tokens := CustomTokensForPay(payFen, tierMask, userTier, version)
	if tokens <= 0 {
		return CustomQuote{}, false
	}
	return CustomQuote{
		TierMask:        tierMask,
		PayFen:          payFen,
		BaseFen:         CustomBaseFen(payFen, tierMask, userTier),
		Tokens:          tokens,
		TierMultiplier:  PlanTierMultiplierMap()[tierMask],
		CrossTierFactor: 1, // 商品不再按档加价（2026-12-08）
		Version:         version,
	}, true
}

// CustomQuoteByTokens 按「我要多少 token」报价
//
// 报价里回填的是**取整后的实付金额**，不是用户输入的 token 数：
// 金额向上取整后按同一公式正算，得到的 token 可能略多于用户所要
// （多给方向安全）。页面展示正算结果，保证「看到的额度 = 实际到账额度」。
func CustomQuoteByTokens(tokens int64, tierMask, userTier int, version string) (CustomQuote, bool) {
	pay, ok := CustomPayForTokens(tokens, tierMask, userTier, version)
	if !ok || pay < CustomMinFen() || pay > CustomMaxFen() {
		return CustomQuote{}, false
	}
	baseFen := CustomBaseFen(pay, tierMask, userTier)
	got := CustomTokensForPay(pay, tierMask, userTier, version)
	if got <= 0 {
		return CustomQuote{}, false
	}
	return CustomQuote{
		TierMask:        tierMask,
		PayFen:          pay,
		BaseFen:         baseFen,
		Tokens:          got,
		TierMultiplier:  PlanTierMultiplierMap()[tierMask],
		CrossTierFactor: 1, // 商品不再按档加价（2026-12-08）
		Version:         version,
	}, true
}
