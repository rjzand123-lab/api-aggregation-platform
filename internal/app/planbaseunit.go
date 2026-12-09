// 额度标定基准：按商品版本与档位取「卖的时候给多少额度」（2026-12-08）。
//
// 从 planmultiplier.go 拆出（那边 276 行超 240 死线）。拆的依据是职责：
// 那边算「包内调用别的模型该扣多快」（分项倍率），本文件只回答「卖的时候
// 按什么价标定额度」——两者都是定价参数，但一个作用于扣减、一个作用于入库，
// 改一个不会影响另一个。
//
// ## 三个基准的分工
//
//	PlanBaseUnit              全峰版 0.1644：假设用户全在高峰跑（成本上限）
//	PlanBaseUnitBalanced      均衡版 0.1335：峰谷各半，高级/最高用
//	PlanBaseUnitBalancedLite  均衡版 0.1430：初级/中级用（只多给 15%）
//
// ## 基准只影响入库的 token_limit
//
// 扣减仍按原始 token 总数累加（见 billing_tokens.go），跨模型折算仍以
// PlanPriceHit/Miss/Out 为分母（见 planmultiplier.go）。两版的差别只在
// 「同一个价，卡片上写多少 token」。
package app

import "strings"

// PlanBaseUnit 包的基准单价（元/百万原始 token）
//
// ## 2026-12-07 从 0.1518 改为 0.1644（比例 93/6/1 → 92/7/1）
//
// 0.398 是按虚拟售价 0.05/2.60/8.80 加权的产物，与真实成本无关。
// 2026-12-06 曾改为官方**峰价**在「命中 93% / 未命中 6% / 输出 1%」下的
// 加权成本 0.1518；需求方随后要求「命中降一点、未命中按原比例、输出 1%」，
// 定稿为 92/7/1：
//
//	0.92*0.0256 + 0.07*1.28 + 0.01*5.12
//	= 0.023552 + 0.0896 + 0.0512 = 0.164352 → 取 4 位 0.1644
//
// 同一售价能给的额度随之少 7.7%（0.1518/0.1644 = 0.9231）。
//
// ## 三项占比之和必须是 100%（易错点）
//
// 上面的算法要求「命中 + 未命中 + 输出 = 100%」，即未命中是**独立的 7%**，
// 不能用 (1-命中)=8% 代替——那会把输出那 1% 重复算进未命中，成本虚高到
// 0.1772（差 7.8%），并导致三项占比之和变成 108%。
//
// 早期代码 PlanRawTokenEstimate 用的是 (1-hit)+out 的写法（该函数 2026-12-07
// 起恒返回 1，额度单位已是原始 token；这里只作历史说明），那是「输出额外
// 叠加」的旧口径；本基准必须用三项互斥的口径，两者不能混。
//
// 取峰价而不是谷价，是为了「即便用户全在峰时跑也不亏」——实际上游成本
// 远低于官方价（自有渠道 0.01 元/百万），所以这个基准留了很厚的安全垫。
//
// 它是商品 token_limit 的标定基准（售价 ÷ (本值 × 包倍率) = 应得额度）。
const PlanBaseUnit = 0.1644

// PlanBaseUnitBalanced 「峰谷各半版」的标定基准（元/百万原始 token）
//
// ## 为什么需要第二个基准（2026-12-08 需求方定稿）
//
// 需求方原话：「我们每个档位做个 50% 高峰包和 100% 高峰包」。
// 全峰版假设用户**全在高峰时段**跑（成本上限，方向安全）；均衡版假设
// 峰谷各半，同样的钱能给更多额度。
//
// 算法与 PlanBaseUnit 完全同构，只把三档单价换成峰谷均值：
//
//	(0.0256+0.0160)/2 × 92% + (1.28+0.80)/2 × 7% + (5.12+3.20)/2 × 1%
//	= 0.019136 + 0.0728 + 0.0416 = 0.133536 → 取 4 位 0.1335
//
// ## 它只影响「卖的时候给多少额度」，不影响任何扣减
//
// 扣减仍走 TokenPlanTokens（原始 token 总数），跨模型折算仍以
// PlanPriceHit/Miss/Out（峰谷加权）为分母。两版的差别只在商品入库时
// token_limit 用哪个基准算出来——也就是**同一个价，卡片上写多少**。
//
// ## 盈亏前提比全峰版更紧
//
// 均衡版的卖价 = 0.1335 × 倍率，比全峰版低 19%。用官方全谷价成本
// （0.1027）衡量，初级（0.0734）与中级（0.0868）会亏；用实测池子成本
// （0.0892）衡量，初级亏 22%、中级亏 3%。所以均衡版只给**高级/最高**
// 两档上架（见 docs/token-plan/产品规则总纲.md），初级/中级只有全峰版。
const PlanBaseUnitBalanced = 0.1335

// PlanBaseUnitBalancedLite 初级/中级「均衡版」的标定基准
//
// ## 为什么这两档要单独一个更保守的值（2026-12-08 需求方原话）
//
// 「b，因为初级的全是免费的上游，人一多就用的慢的要死」。
//
// 初级/中级档的源全是免费号池，没有付费容量兜底。若也给 +23% 的量，
// 免费池的并发会被这些包吃满，所有初级用户体验一起变慢——**卖出去的
// 额度变成了排队时间**。所以这两档的均衡版只多给 15%，把增量压在
// 免费池能承受的范围内。
//
// 取值：PlanBaseUnit ÷ 1.15 = 0.1644/1.15 = 0.142957 → 取 4 位 0.1430。
// 于是「同样售价，初级/中级均衡版 = 全峰版 × 1.15」，可直接验证。
const PlanBaseUnitBalancedLite = 0.1430

// planVersionBalanced 商品的备注里标记「峰谷各半版」时返回 true
//
// ## 为什么用备注判断而不是加一列
//
// 版本只影响「入库时 token_limit 按哪个基准算」，是一次性的标定参数，
// 不参与任何运行时判定（扣减、发货、退款全都不看它）。为它加一列要动
// products 表结构、后台表单、导入脚本、发货快照四处；而备注本来就存着
// 这行包的来源说明，写进去零成本。
//
// 代价是备注被改掉时判据会失效——所以测试（planpricing_consistency_test.go）
// 会按备注反算每个包的额度，改错了立刻报红，不会静默漂移。
func planVersionBalanced(remark string) bool {
	return strings.Contains(remark, "峰谷各半版")
}

// PlanBaseUnitByVersion 按版本与档位取标定基准
//
// 参数：
//
//	version 商品版本标记（"50" = 均衡版，其余 = 全峰版）
//	tierMask 档位掩码（1 初级 / 2 中级 / 4 高级 / 8 最高）
//
// ## 为什么版本与档位的对应必须收在一处
//
// 「均衡版在初级/中级用 lite 基准、在高级/最高用 0.1335」是一个产品决策。
// 让调用方自己 if 的话，后台换算器、商品导入脚本、发货回填三处各写一遍，
// 迟早有一处漏掉——那时的表现是「页面按 +15% 算、实际入库按 +23%」，
// 用户拿计算器一验就对不上，而这类偏差不会报任何错。
func PlanBaseUnitByVersion(version string, tierMask int) float64 {
	if version != "50" {
		return PlanBaseUnit
	}
	if tierMask == 1 || tierMask == 2 {
		return PlanBaseUnitBalancedLite
	}
	return PlanBaseUnitBalanced
}

// PlanBaseUnitForProduct 某个商品该用哪个标定基准
//
// PlanVersionOf 商品版本标记（"50" = 均衡版 / "100" = 全峰版）
//
// 供用户端下发：版本只影响标定基准，不是敏感信息，但**备注本身**是
// 管理员内部经营信息（渠道类型、包倍率），不能整段下发。
// 判据仍只在这一处（planVersionBalanced），前端不得自己猜。
func PlanVersionOf(p *Product) string {
	if p != nil && planVersionBalanced(p.Remark) {
		return "50"
	}
	return "100"
}

// PlanVersionMark 备注里那句版本标记本身（"峰谷各半版" / 空串）
//
// 存在理由：已上线的前端（static/js/user-shop-quota.js 的 isBalanced 与
// user-shop-card.js 的版本标签）仍按「remark 里是否含峰谷各半版」判断版本。
// 后端不再下发整段 remark 之后，这里只回**标记本身**——前端行为不变，
// 而渠道名、包倍率这类内部信息不再出库。
func PlanVersionMark(p *Product) string {
	if p != nil && planVersionBalanced(p.Remark) {
		return "峰谷各半版"
	}
	return ""
}

// PlanBaseUnitForProduct 某个商品该用哪个标定基准
//
// 判据只看商品自己的备注（见 planVersionBalanced）。单独成函数是因为
// 测试与后台换算器都要用同一条判据——两处各写一遍时，会出现
// 「测试按均衡版校验、后台按全峰版算」这种两边都自洽、合起来错的情况。
func PlanBaseUnitForProduct(p *Product) float64 {
	if p == nil {
		return PlanBaseUnit
	}
	v := ""
	if planVersionBalanced(p.Remark) {
		v = "50"
	}
	return PlanBaseUnitByVersion(v, p.TierMask)
}
