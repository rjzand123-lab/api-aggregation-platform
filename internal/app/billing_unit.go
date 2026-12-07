// 额度用量的两种量纲与它们之间的换算（2026-12-07）。
//
// 从 billing_uncovered.go 拆出（审查 2026-12-07 #4 的建议也是「把量纲算术
// 单独收口」）：那个文件只管「没被包覆盖的用量怎么结清」，本文件只管
// 「一次调用该扣多少、值多少钱」。
//
// ## 两种量纲（混用就是资损，写在最前面）
//
//	计费 token（旧口径）  = 未命中 + 输出 + 缓存/10，三项各自乘跨模型倍率
//	                        → 额度包 token_limit / token_used 的单位
//	金额加权等价总量       = (hit*0.05 + miss*2.60 + out*8.80) / PlanBasePrice
//	                        → 分项路径左侧与右侧统一使用的单位
//
// 两者只在基准成色下相等；实测画像（命中 96.4%）差 3.37 倍。所以：
//
//	· 扣包一律用「计费 token」（包的额度是按它标定的）
//	· 切金额一律用「金额加权等价总量」（charged 是元，比例必须按钱算）
//	· 两个量相除之前**必须先换算到同一量纲**，见 uncoveredUnits
package app

import (
	"math"

	"aiapigo/internal/app/usergrant"
)

// planBilledTokens 合计池口径下，一次调用应扣多少计费 token（含跨模型倍率）
//
// ## 为什么不能直接 TokenPlanTokens(tokens)
//
// TokenPlanTokens 只回答「这批用量按锚模型该扣多少」，它不知道这次用的是
// 哪个模型。合计池包的额度是按锚模型（deepseek-flash）标定的，用户调更贵的
// 模型时必须按比例多扣，否则贵模型等于免费。
//
// ## 为什么三项分别乘而不是总量乘一个平均倍率
//
// 三项单价差 200 倍（命中 0.0256 / 未命中 1.28 / 输出 5.12）。若取一个平均
// 倍率，会出现「全是输出」与「全是命中」扣成同一个数——而前者真实成本是
// 后者的 200 倍。必须逐项乘，再按 TokenPlanTokens 的同一套折算合成一个数：
//
//	计费 token = miss×mult.Miss + out×mult.Out + (hit×mult.Hit)/10
//
// 与 TokenPlanTokens 的唯一区别是三项各带了倍率；锚模型倍率恒 1/1/1，
// 所以锚模型的结果与原口径逐 token 相同（有测试盯着这条）。
//
// ## 倍率读不到时怎么办
//
// CrossModelMultiplier 在模型名为空/查不到价时返回 1/1/1，等价于原口径。
// 宁可按锚模型扣也不少扣：少扣是资损，多扣是客诉，前者不可逆。
func planBilledTokens(u Usage, a *App, sourceID int, model string) int64 {
	billed, _ := planUnits(u, a, sourceID, model)
	return billed
}

// planUnits 一次算清两个数：扣包的计费 token 与切金额用的金额加权等价总量
//
// ## 为什么合成一个函数（而不是各算各的）
//
// 两个数必须用**同一个**跨模型倍率。分开算就要调两次 CrossModelMultiplier，
// 而它内部是未缓存的 price_rules 查询：一次请求多一次库往返不说，两次读
// 之间价格若被管理员改掉，还会出现「扣减按旧价、比例按新价」的错配，
// 账面上完全看不出来。
//
// 模型名为空（价格算 0 的早退分支）时不查价：两个数都按锚模型口径，
// 此时 charged 也是 0，settleUncoveredTokens 根本不会切钱。
func planUnits(u Usage, a *App, sourceID int, model string) (billed, money int64) {
	if u.Prompt <= 0 && u.Completion <= 0 && u.Cached <= 0 {
		return 0, 0
	}
	if model == "" || a == nil {
		n := TokenPlanTokens(u)
		return n, n
	}
	raw := planPartUsage(u)
	mult := usergrant.PartMultiplier{}
	mult.Hit, mult.Miss, mult.Out = CrossModelMultiplier(a, sourceID, model)
	mult = mult.Normalize()
	v := float64(raw.Miss)*mult.Miss +
		float64(raw.Out)*mult.Out +
		float64(raw.Hit)*mult.Hit/tokenPlanCacheDivisor
	if v <= 0 {
		return 0, planPartUnits(raw, mult)
	}
	return int64(math.Round(v)), planPartUnits(raw, mult)
}

// uncoveredUnits 把「计费 token 量纲的未覆盖量」换算到金额加权量纲
//
// ## 为什么必须换算（审查 #4）
//
// settleUncoveredTokens 里的比例是 ratio = leftover/total，然后
// `金额 = charged × ratio`。charged 是元，所以分子分母**都**必须是金额加权量。
//
// 单列（合计池）路径的扣减发生在计费 token 量纲上（ConsumeTier 只认这个），
// 因此 leftover 天然是计费 token 个数。直接把「计费 token 个数的未覆盖量」
// 除以「金额加权的合计用量」是两个量纲相除：真实画像下比值会偏 3.37 倍，
// 而且方向随用量构成漂移（输出重的少收、命中重的多收），对账时无从解释。
//
// 所以这里用**同一个换算因子**把未覆盖量搬到金额量纲：
//
//	money = moneyTotal × leftover / billedTotal
//
// 于是 ratio = money/moneyTotal 与 leftover/billedTotal 严格等价——
// 「按比例切金额」这条业务口径一字不改（该少收多少还是多少），改掉的是
// 「分子分母写着两套单位」这个隐患：后来的人若只换分母不换分子，就会立刻
// 产生 3.37 倍错账，而这正是审查 #4 指出的那个 bug 的形态。
//
// billedTotal <= 0（本次没有计费 token，比如纯缓存且不足 10 个）时返回 0：
// 那种情况下本来就没有可扣的量，也就没有未覆盖金额。
func uncoveredUnits(leftover, billedTotal, moneyTotal int64) int64 {
	if leftover <= 0 || billedTotal <= 0 || moneyTotal <= 0 {
		return 0
	}
	out := int64(math.Round(float64(leftover) * float64(moneyTotal) / float64(billedTotal)))
	if out > moneyTotal {
		out = moneyTotal
	}
	if out < 0 {
		out = 0
	}
	return out
}
