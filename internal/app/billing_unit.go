// 额度用量的两种量纲与它们之间的换算（2026-12-07）。
//
// 与 billing_tokens.go 的分工：
//
//	billing_tokens.go  一次用量怎么拆三项、怎么合成「计费 token」
//	本文件              计费 token 与「金额加权等价总量」两种量纲怎么换
//
// 拆开的原因：前者的改动理由是「钳负与倍率口径」，后者的改动理由是
// 「比例的分母该用哪个量」。混在一个文件里，改比例时很容易顺手动到钳负。
//
// ## 两种量纲（混用就是资损，写在最前面）
//
//	额度 token（2026-12-07 定稿） = 未命中 + 输出 + 缓存，三项各自乘跨模型倍率
//	                                （缓存不打折，即 prompt + completion）
//	                                → 额度包 token_limit / token_used 的单位
//	金额加权等价总量               = (hit*命中价 + miss*未命中价 + out*输出价) ÷ 基准价
//	                                → 分项路径左侧与右侧统一使用的单位
//
// 两者只在基准成色（93/6/1）下相等；实测画像下差数倍，方向随用量构成漂移。所以：
//
//	· 扣包一律用「额度 token」（包的额度是按它标定的）
//	· 切金额一律用「金额加权等价总量」（charged 是元，比例必须按钱算）
//	· 两个量相除之前**必须先换算到同一量纲**，见 uncoveredUnits
//
// 注意：2026-12-07 之前额度 token 叫「计费 token」且缓存按 1/10 折算，
// 那次改动只去掉了折扣，**没有**改变「两种量纲不能混用」这条结论。
package app

import (
	"math"

	"aiapigo/internal/app/usergrant"
)

// planBilledTokens 合计池口径下，一次调用应扣多少额度 token（含跨模型倍率）
//
// 单列（合计池）包的额度按锚模型标定，用户调更贵的模型必须按比例多扣，
// 否则贵模型等于免费（2026-12-07 修的就是这条路上倍率完全没生效）。
// 折算与钳负在 billing_tokens.go，这里只负责取倍率并同时给出两个量。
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
// 模型名为空（价格算 0 的早退分支）时不查价：两个数都按锚模型口径（相等），
// 此时 charged 也是 0，settleUncoveredTokens 根本不会切钱。
func planUnits(u Usage, a *App, sourceID int, model string) (billed, money int64) {
	billed, money, _ = planUnitsOut(u, a, sourceID, model)
	return billed, money
}

// planUnitsOut 同 planUnits，额外给出「本次用量里的输出」折成额度 token 的量
//
// ## 为什么输出要单独算出来（2026-12-07）
//
// 额度包上的「已用输出」是输出防护规则的唯一分母来源（见
// usergrant/grant_pause.go）。合计池路径此前只累加总量、从不记输出，
// 于是「输出占本份额度」这个指标在库里根本不存在。
//
// 输出单独乘倍率再取整，而不是从 billed 里估一个比例：三项倍率不同，
// 按总量比例反推输出会让「贵模型跑短输出」与「锚模型跑长输出」
// 记成同一个数，防护判据随之失真。
func planUnitsOut(u Usage, a *App, sourceID int, model string) (billed, money, out int64) {
	raw := SplitUsage(u)
	if raw.Hit <= 0 && raw.Miss <= 0 && raw.Out <= 0 {
		return 0, 0, 0
	}
	if model == "" || a == nil {
		n := billTokensFromParts(raw.Hit, raw.Miss, raw.Out)
		return n, n, raw.Out
	}
	mult := usergrant.PartMultiplier{}
	mult.Hit, mult.Miss, mult.Out = CrossModelMultiplier(a, sourceID, model)
	mult = mult.Normalize()
	// 归一后再用：CrossModelMultiplier 在极便宜模型上可能算出 0 倍率，
	// 0 会让该分项永不扣减（白送）。planPartUnits 内部同样 Normalize，
	// 两个数必须走同一套倍率，否则「扣减按 0、比例按 1」又是一次错配。
	out = int64(math.Round(float64(raw.Out) * mult.Out))
	if out < 0 {
		out = 0
	}
	return tokensFromSplit(raw, mult), planPartUnits(raw, mult), out
}

// uncoveredUnits 把「计费 token 量纲的未覆盖量」换算到金额加权量纲
//
// ## 为什么必须换算（审查 2026-12-07 #4）
//
// settleUncoveredTokens 里的比例是 ratio = leftover/total，然后
// `金额 = charged × ratio`。charged 是元，所以分子分母**都**必须是金额加权量。
//
// 单列（合计池）路径的扣减发生在计费 token 量纲上（ConsumeTier 只认这个），
// 因此 leftover 天然是计费 token 个数。直接把「计费 token 个数的未覆盖量」
// 除以「金额加权的合计用量」是两个量纲相除：比值会偏数倍，而且方向随用量
// 构成漂移（输出重的少收、命中重的多收），对账时无从解释。
//
// 所以这里用**同一个换算因子**把未覆盖量搬到金额量纲：
//
//	money = moneyTotal × leftover / billedTotal
//
// 于是 ratio = money/moneyTotal 与 leftover/billedTotal 严格等价——
// 「按比例切金额」这条业务口径一字不改（该少收多少还是多少），改掉的是
// 「分子分母写着两套单位」这个隐患：后来的人若只换分母不换分子，就会立刻
// 产生数倍错账，而这正是审查 #4 指出的那个 bug 的形态。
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
