// 一次用量 → 计费 token 的唯一实现（2026-12-07 审查 #1 收敛）。
//
// ## 这个文件回答什么
//
//	SplitUsage          原始 Usage → 命中 / 未命中 / 输出三项（钳负只在这里做）
//	PlanTokens          三项 × 跨模型倍率 → 一个标量（额度包 token_limit 的单位）
//	billTokensFromParts 三项合成计费 token 的那条算术（全仓只此一份）
//
// ## 为什么必须收敛成一个文件
//
// 同一件事原本有三份实现：TokenPlanTokens（billingchannel.go）、
// planBilledTokens（billing_unit.go）与 planPartUsage（planmultiplier_parts.go）。
// 三份的钳负已经各不相同 —— 输入 Prompt=100 / Completion=-200 时，
// TokenPlanTokens 返回 0（整笔免单），分项路径返回 100（照收未命中的钱）；
// Cached > Prompt 时两边相差 (cached-prompt)/10。同一份脏数据在扣包路径与
// 切金额路径上算出不同的钱，这类错误不报错，只让账对不上。
//
// 现在钳负只有 SplitUsage 一处、合成只有 billTokensFromParts 一处。两处分叉
// 的裁定结果（写在这里，免得后来者以为哪一边是漏改）：
//
//	负 Completion    按 0 钳（fail-closed）。旧 TokenPlanTokens 是「先求和再钳 0」，
//	                 等于把整笔计费抹成 0 —— 脏数据变成免单后门；钱的路径
//	                 （BillingCost）一直逐项钳负，现在两边一致。
//	Cached > Prompt  命中量**不**钳到 prompt，只把未命中钳 0。旧 TokenPlanTokens
//	                 是这个口径，且有测试与 Anthropic 形状的源（cache 单独计）
//	                 作依据；改了会让全部存量包的额度标定失效。
//
// ## 量纲（混用就是资损）
//
//	计费 token    = miss + out + hit/tokenPlanCacheDivisor，三项各自乘跨模型倍率
//	                → 额度包 token_limit / token_used 的单位
//	金额加权等价量 = (hit*命中价 + miss*未命中价 + out*输出价) ÷ 基准价
//	                → 切金额时的比例分母（见 billing_unit.go）
//
// 两者只在基准成色下相等，实测画像下差数倍，所以不能互相替代：
// 扣包一律用计费 token，切金额一律用金额加权等价量。
package app

import (
	"math"

	"aiapigo/internal/app/usergrant"
)

// tokenPlanCacheDivisor 缓存命中的输入按 1/N 计入额度
//
// 需求方的用户画像是编程工具（Claude Code / Cursor）：实测缓存命中率 96%、
// 输出只占输入的 0.5%。若三者等权累加，一个重度用户一天就能吃掉 4000 万
// 「额度 token」，而其中 96% 是缓存命中 —— 用户会觉得「我明明没问几句话，
// 额度就没了」。缓存的上游成本确实远低于未命中（价格表里缓存价约为输入价
// 的 2%），所以按 1/10 折算既反映真实成本差异，又不会让用户觉得额度是假的。
//
// 为什么不是对齐成本的 1/50：折算系数的作用是「让额度数字符合用户直觉」，
// 不是精确还原成本。1/50 会让缓存几乎不计入，额度包就变成「只算输出」的
// 计价，用户反而更难预估。1/10 对平台偏保守，但差距在可解释范围内。
const tokenPlanCacheDivisor = 10

// SplitUsage 把一次原始用量拆成三项（唯一拆分点，钳负全在这里）
//
// ## Prompt 已包含 Cached
//
// 未命中必须相减得到，不能拿 Prompt 当未命中再去加一次 Cached。旧实现
// （2026-12-05 前）正是这么写的，90% 命中率下把计费 token 虚增 460%，
// 用户买的包额度凭空少 5 倍。
//
// ## 钳负规则（与旧 TokenPlanTokens 逐 token 一致，2026-12-07）
//
//	prompt < 0      按 0（负输入量不存在）
//	cached < 0      按 0（负命中量会让未命中虚增）
//	completion < 0  按 0（负输出不得冲掉未命中的计费，见下）
//	cached > prompt **不钳**，只把未命中钳到 0
//
// ## 为什么 cached > prompt 不钳到 prompt
//
// 两条理由，都要紧：
//
//	① 旧口径如此，且有测试钉住（billingchannel_test.go 的「缓存超过输入」
//	   用例：Prompt=100 / Cached=500 必须记 50）。额度包的 token_limit 全是
//	   按旧口径标定的，这里改一次，全部存量包的额度都会变。
//	② 这不是脏数据那么简单：Anthropic 形状的上游把 cache_read_input_tokens
//	   **单独**列在 usage 里、input_tokens 不含它（见 ExtractUsageTokens）。
//	   「缓存量大于输入量」在那类源上是正常形态，把命中钳到输入量会少收
//	   一大截缓存费。
//
// 钱的路径（BillingCost / splitCostParts）仍按 min(prompt, cached) 钳 —— 那条
// 口径这次没动（见 billing_part2.go）。两条路径在这个退化面上不一致是**已知**
// 的，改任一侧都会动到真实金额，属于口径变更而非修复。
func SplitUsage(u Usage) usergrant.PartUsage {
	prompt := int64(u.Prompt)
	if prompt < 0 {
		prompt = 0
	}
	hit := int64(u.Cached)
	if hit < 0 {
		hit = 0
	}
	miss := prompt - hit
	if miss < 0 {
		// 命中量超过输入总量：未命中按 0，不外溢成负数
		miss = 0
	}
	out := int64(u.Completion)
	if out < 0 {
		out = 0
	}
	return usergrant.PartUsage{Hit: hit, Miss: miss, Out: out}
}

// PlanTokens 一次用量的计费 token（唯一合成点）
//
// ## 为什么三项分别乘倍率，而不是总量乘一个平均倍率
//
// 三项单价差 200 倍（命中 0.0256 / 未命中 1.28 / 输出 5.12）。若取平均倍率，
// 「全是输出」与「全是命中」会扣成同一个数，而前者真实成本是后者的 200 倍。
//
// ## 倍率 1/1/1 时必须逐 token 复现旧口径
//
// 24 个在售包的 token_limit 与历史包的额度都是按锚模型口径标定的：
//
//	计费 token = miss + out + hit/10
//
// 所以 m = 1/1/1 时本函数必须逐 token 等于这条式子（planbilled_test.go 有
// sweep 钉住），倍率只在非锚模型上生效。改了这条，全部用户的额度消耗速度
// 都会跟着变，属于口径变更而非修复。
func PlanTokens(u Usage, m usergrant.PartMultiplier) int64 {
	return tokensFromSplit(SplitUsage(u), m)
}

// tokensFromSplit 三项原始量经倍率合成计费 token
//
// 三项各自 round 再合成，而不是把浮点相加后 round 一次：分项扣减
// （usergrant.Scaled）就是逐项 round 的，单列路径必须与它同口径，
// 否则同一份用量在两条路径上会差出几个 token，而这两个数会被互相
// 当成分母（见 uncoveredUnits）用。
func tokensFromSplit(p usergrant.PartUsage, m usergrant.PartMultiplier) int64 {
	m = m.Normalize()
	return billTokensFromParts(
		int64(math.Round(float64(p.Hit)*m.Hit)),
		int64(math.Round(float64(p.Miss)*m.Miss)),
		int64(math.Round(float64(p.Out)*m.Out)),
	)
}

// billTokensFromParts 三项（已乘倍率）合成计费 token —— 这条算术全仓只此一份
//
// 缓存项用整数除法（向下取整）而不是四舍五入：锚模型口径就是
// hit/tokenPlanCacheDivisor 的整除，改成四舍五入会让历史包标定的额度跟着漂
// （缓存在编程画像里占 96%，每百万次调用能差出六位数额度）。
//
// 入参可能来自别处（refund 的账实对照是 SQL 聚合出来的三项），
// 所以这里再钳一次负值：负项参与求和会把额度倒赚回去。
func billTokensFromParts(hit, miss, out int64) int64 {
	if hit < 0 {
		hit = 0
	}
	if miss < 0 {
		miss = 0
	}
	if out < 0 {
		out = 0
	}
	n := miss + out + hit/tokenPlanCacheDivisor
	if n < 0 {
		// 三项都已钳非负时进不来，留作兜底：宁可记 0，不可记负数
		return 0
	}
	return n
}

// TokenPlanTokens 锚模型口径（1/1/1）下本次用量的计费 token
//
// 本体只有 PlanTokens 一处：这个函数是「历史包的 token_limit 按什么单位
// 标定」的对外名字 —— usergrant 侧的注释、freedaily 的免费额度、refund 的
// 账实对照都以「TokenPlanTokens」为口径说明，改名会扯断那些引用。
//
// 保留它还有一个好处：调用方一眼能看出「这里要的是锚模型口径」，
// 不必去判断 PartMultiplier 的零值会不会被 Normalize 兜成 1。
func TokenPlanTokens(u Usage) int64 {
	return PlanTokens(u, usergrant.PartMultiplier{Hit: 1, Miss: 1, Out: 1})
}
