// 自定义额度包的定价（2026-12-08）。
//
// ## 需求
//
// 「按照每个档位的那种价格体系去新增一个自定义，就是可以选择自定义输入
// 金额，然后购买对应 token 或者输入对应 token 支付对应金额。你要记得初级、
// 中级、高级、最高，它四个是有差别的哦。」
//
// 所以四档各有一个自定义入口，用的是**同一套**标定公式，只是倍率不同。
//
// ## 公式（与预设包逐字同源）
//
//	基准价 = 实付 ÷ 跨档倍率
//	额度   = 基准价 ÷ (PlanBaseUnit × 档位倍率) × 100 万
//
// 为什么先除跨档倍率：预设包的价格就是「基准价 × 跨档倍率」（见
// productprice.go），自定义包必须与之等价，否则同一个 10 元买同样的额度
// 却付不同的钱——低等级用户只要绕到自定义入口，就能用一半的钱拿到
// 和预设一模一样的额度与档位权限。那不是优惠，是给整套定价开了一个洞。
//
// ## 为什么用 ROUND 而不是截断
//
// 预设商品的 token_limit 由 migrate_planbase_v2.go 用 math.Round 写入。
// 自定义包若用截断，用户会看到「预设 10 元给 110,595,001，我自定义 10 元
// 只给 110,595,000」——差 1 个 token 也要解释，而解释不了。
//
// ## 为什么反向（token → 金额）要向上取整到分
//
// 用户要的是「给我 N 个 token」，额度是他指定的，不能少给。所以金额
// 只能向上取整，多收最多 1 分；向下取整会变成「付了钱额度少一个」。
package app

import "math"

const (
	// CustomMinFen 自定义额度包单笔下限（分）。与自助充值同一下限：
	// 金额由用户自己填，1 元是「不刷无意义订单」的护栏。
	CustomMinFen = 100
	// CustomMaxFen 单笔上限（分）。与 payMaxAmount 同值，
	// 不另立一套上限——两处不一致时用户会在两个页面看到不同的限制。
	CustomMaxFen = 5000000
)

// CustomTierValid 该档位是否支持自定义额度包（只认四档掩码）
//
// 不接受 0（不挂档位）与组合掩码（如 3）：自定义包必须明确「买哪一档」，
// 组合掩码在发货侧会被 SingleTierOf 折叠成单档，而价格却按组合算——
// 那是两套口径，宁可直接拒。
func CustomTierValid(tierMask int) bool {
	switch tierMask {
	case 1, 2, 4, 8:
		return true
	}
	return false
}

// CustomBaseFen 实付金额 → 基准价（分）
//
// factor 来自 crossTierFactors，与预设商品同源。除法用 math.Round：
// 实付 13 元、跨档 1.3 倍时基准价是 10 元整，不取整会得到 1000.0000000000001
// 或 999.9999999999999，后续额度换算会差几百个 token。
func CustomBaseFen(payFen, tierMask, userTier int) int {
	if payFen <= 0 || !CustomTierValid(tierMask) {
		return 0
	}
	f := CrossTierFactorForProduct(userTier, tierMask)
	if f <= 0 {
		return 0
	}
	return int(math.Round(float64(payFen) / f))
}

// CustomPayFen 基准价 → 实付金额（分），向上取整
func CustomPayFen(baseFen, tierMask, userTier int) int {
	if baseFen <= 0 || !CustomTierValid(tierMask) {
		return 0
	}
	f := CrossTierFactorForProduct(userTier, tierMask)
	if f <= 0 {
		return 0
	}
	return int(math.Ceil(float64(baseFen) * f))
}

// CustomTokensForPay 实付金额 → 应得额度（token 数）
//
// ## version 参数（2026-12-08 需求方选 A）
//
// 「自定义购买不应该和 token plan 包的计算方式一模一样嘛，只不过我们是
// 选择输入了两个变量而已」——对，所以自定义入口也支持两版：
//
//	"" / "100"  标准版（全峰基准）
//	"50"        均衡版（峰谷各半基准，同价多给）
//
// 与预设包**同一条公式、同一组基准**（app.PlanBaseUnitByVersion）。
// 传空串等于标准版，让老调用点（含测试）不用改也能编译。
//
// 返回 0 表示入参不成立（档位非法 / 金额为 0），调用方必须拒绝下单，
// 绝不能把 0 当成「不限量」发出去（token_limit=0 的语义正是无限）。
func CustomTokensForPay(payFen, tierMask, userTier int, version string) int64 {
	baseFen := CustomBaseFen(payFen, tierMask, userTier)
	if baseFen <= 0 {
		return 0
	}
	m, ok := PlanTierMultiplierMap()[tierMask]
	if !ok || m <= 0 {
		return 0
	}
	// 基准按版本与档位取，与预设商品同源（PlanBaseUnitForProduct 内部
	// 也调 PlanBaseUnitByVersion）。两处一旦分叉，自定义包与预设包就会
	// 出现「同价不同量」。
	base := PlanBaseUnitByVersion(version, tierMask)
	if base <= 0 {
		return 0
	}
	return int64(math.Round(float64(baseFen) / 100 / (base * m) * 1e6 * planBillPerRaw()))
}

// CustomPayForTokens 额度（token 数）→ 应付金额（分）
//
// 先按标定公式反算基准价（四舍五入到分），再乘跨档倍率并向上取整。
// 两步都取整而不是只取一次：中间那个「基准价」是给用户看的锚点
// （页面会写「折合基准价 X 元」），它必须是一个整数分，否则用户按它
// 复算会得到对不上的数。
func CustomPayForTokens(tokens int64, tierMask, userTier int, version string) (int, bool) {
	if tokens <= 0 || !CustomTierValid(tierMask) {
		return 0, false
	}
	m, ok := PlanTierMultiplierMap()[tierMask]
	if !ok || m <= 0 {
		return 0, false
	}
	base := PlanBaseUnitByVersion(version, tierMask)
	if base <= 0 {
		return 0, false
	}
	baseFen := int(math.Round(float64(tokens) / 1e6 * base * m * 100 / planBillPerRaw()))
	if baseFen <= 0 {
		return 0, false
	}
	pay := CustomPayFen(baseFen, tierMask, userTier)
	if pay <= 0 {
		return 0, false
	}
	// ## 补偿一轮：取整后必须仍够数（2026-12-08）
	//
	// 反算是两次取整（先四舍五入到分、再向上取整到分），两次都可能把
	// 金额压到「正算回来不够用户要的那个数」。实测：要 10,000,001 个
	// token，反算 90 分，正算回去只有 9,953,550——少了 0.5%。
	//
	// 用户指定的额度不能少给，所以这里逐步加 1 分直到正算够数。
	// 循环上限 1000 次只是防御性护栏（正常 1~2 次即满足），
	// 不会真的跑满——真跑满说明公式坏了，宁可返回失败也不返回错的价。
	for i := 0; i < 1000; i++ {
		if CustomTokensForPay(pay, tierMask, userTier, version) >= tokens {
			return pay, true
		}
		pay++
	}
	return 0, false
}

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
	// CrossTierFactor 该用户买这一档的跨档倍率（1.0 / 1.3 / 1.6 / 2.0）
	CrossTierFactor float64
	// Version 商品版本（"" 或 "100" = 标准版 / "50" = 均衡版）
	//
	// 回填进报价是为了让下单快照能记下「这一单按哪版标定」——
	// 发货侧只认快照，不认当前货架状态（货架随时可能改）。
	Version string
}

// CustomQuoteByPay 按「我要付多少钱」报价
func CustomQuoteByPay(payFen, tierMask, userTier int, version string) (CustomQuote, bool) {
	if payFen < CustomMinFen || payFen > CustomMaxFen {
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
		CrossTierFactor: CrossTierFactorForProduct(userTier, tierMask),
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
	if !ok || pay < CustomMinFen || pay > CustomMaxFen {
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
		CrossTierFactor: CrossTierFactorForProduct(userTier, tierMask),
		Version:         version,
	}, true
}
