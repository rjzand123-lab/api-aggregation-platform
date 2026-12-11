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
//	额度 = 实付 ÷ (PlanBaseUnit × 档位倍率) × 100 万
//
// ## 2026-12-08：不再除跨档倍率
//
// 旧公式是「基准价 = 实付 ÷ 跨档倍率」，因为当时预设包价格 = 基准价 ×
// 跨档倍率。商品定价撤销按档加价后（见 productprice.go），预设包标价
// 就是实付，自定义包必须同步，否则两个入口会差 4 倍：
//
//	预设「最高包」9.8 元 → 5468 万 token
//	自定义 10 元最高档（旧口径 ÷2.0）→ 只有 1690 万
//
// 跨档加价没有消失，只是改由**包倍率**表达（四档 0.2444/0.3756/0.5689/0.80
// 逐级放大，买包省从 76% 递减到 20%）。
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

// CustomMinFen 自定义额度包单笔下限（分）。与自助充值同一下限：
// 金额由用户自己填，1 元是「不刷无意义订单」的护栏。
//
// ## 2026-12-11 起可配（后台「商品 · 额度包参数」）
//
// 出厂默认 100 分；运行时读 planparams.go 的快照。写成函数而不是常量，
// 是因为常量无法随设置变化——而「用户能自助填多少」正是运营要调的东西。
func CustomMinFen() int { return planParams().CustomMinFen }

// CustomMaxFen 单笔上限（分）。出厂默认 5000000（5 万元）。
//
// 与 payMaxAmount 同值，不另立一套上限——两处不一致时用户会在两个页面
// 看到不同的限制。上限必须 ≥ 下限，planparams.go 的 readPlanParams
// 会在读到非法组合时整对回落默认值。
func CustomMaxFen() int { return planParams().CustomMaxFen }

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
// ## 2026-12-08 撤销跨档倍率：实付金额就是基准价
//
// 与预设商品同步（见 productprice.go 的撤销说明）。若不一起改，
// 自定义入口会与预设包自相矛盾：
//
//	预设「最高包」9.8 元 → 6623 万 token
//	自定义 10 元最高档（旧口径除以 ×2.0）→ 只有 1690 万
//
// 同样一笔钱，两个入口差 4 倍。用户对比一下就会来质问。
//
// userTier 与 tierMask 保留在签名里只为不牵动调用点：它们仍用于
// **额度标定**（按档位取包倍率与基准），只是不再参与价格换算。
func CustomBaseFen(payFen, tierMask, userTier int) int {
	_ = userTier
	if payFen <= 0 || !CustomTierValid(tierMask) {
		return 0
	}
	return payFen
}

// CustomPayFen 基准价 → 实付金额（分）
//
// 同上：两者现在相等，保留成函数是因为调用点按「基准价 → 实付」的
// 方向组织，日后若要恢复按档定价，改这一处即可。
func CustomPayFen(baseFen, tierMask, userTier int) int {
	_ = userTier
	if baseFen <= 0 || !CustomTierValid(tierMask) {
		return 0
	}
	return baseFen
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
