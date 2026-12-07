// 包倍率与额度标定（2026-12-06 从 planmultiplier.go 拆出）。
//
// 拆分理由：planmultiplier.go 原本只负责「跨模型分项倍率」，加入包倍率后
// 超过 200 行目标线。两者职责不同——一个算「调用别的模型要乘几倍」，
// 一个算「卖这个包该给多少额度」，放一起会让改包价的人误改跨模型分母。
package app

// planTierMultiplier 四档的包倍率（售价 → 额度的除数）
//
// ## 为什么要有这个常量（2026-12-06 新增）
//
// 在此之前，包倍率**只存在于数据库的 24 条商品记录和 scripts/plan-calc.py 里**，
// 代码里没有任何唯一定义。后果是后台新建包时前端走的是「按量价 × 档位折扣」
// 那套旧算法（见 plan-pricing.js 的 tokensForPrice），算出来的额度与既有
// 24 个包偏差 62%~74%——同一个货架上摆着两套标定口径。
//
// 现在把它收成唯一来源，由 ?route=plan_pricing 下发给后台换算 UI。
//
// ## 倍率全部 < 1 的盈亏前提（2026-12-07 下调）
//
// 四档倍率 0.55 / 0.65 / 0.80 / 0.90 全部小于 1，即「同样的钱给更多量」。
// 这在**官方价**下必然亏损：用户跑满的成本 = 售价 × 上游成本 ÷ (基准 × 倍率)，
// 要成本 ≤ 售价就必须 倍率 ≥ 上游成本/基准，而基准已取官方峰价成本。
//
// 之所以能这么定，是因为实际上游是**免费号池 + 低价付费源**（0 ~ 0.01 元/百万
// 原始 token），不是官方价：
//
//	上游成本 0       → 毛利率 100%
//	上游成本 0.01    → 毛利率 88%~93%
//	上游成本 0.1518  → 毛利率 -11%~-82%（亏）
//
// 所以本组倍率的**前提条件是「包不落到官方价源上」**。若将来把官方源
// 接进池子且包可以路由到它，必须先加「包的源限制」或重新上调倍率，
// 否则用户用包调官方模型会直接亏钱。
//
// 下调原因（需求方 2026-12-07）：高级/最高档原来 1.6/2.0 比按量付费贵，
// 用户算完不会买。下调后四档都比**峰价**便宜（0.55~0.90 倍），
// 且梯度仍在：初级最便宜、最高档最接近峰价。
func planTierMultiplier(tierMask int) float64 {
	switch tierMask {
	case 1: // 初级
		return 0.55
	case 2: // 中级
		return 0.65
	case 4: // 高级
		return 0.80
	case 8: // 最高
		return 0.90
	}
	return 0.65
}

// PlanTierMultiplierMap 四档倍率的只读副本（供下发 JSON）
//
// 返回副本而不是直接暴露 map：调用方拿到后若就地修改，会静默改变
// 所有后续的额度换算，而这类 bug 极难从现象反推。
func PlanTierMultiplierMap() map[int]float64 {
	out := make(map[int]float64, 4)
	for _, m := range []int{1, 2, 4, 8} {
		out[m] = planTierMultiplier(m)
	}
	return out
}

// PlanTokensForPrice 按基准价与包倍率算应得额度（原始 token）
//
// 后台新建包与 scripts/plan-calc.py 必须用同一个公式，否则「脚本算出
// 一个数、页面填另一个数」，管理员无从判断哪个对。取整到万位与
// 前端历史行为一致（多给一点对用户有利）。
func PlanTokensForPrice(priceFen int, tierMask int) int64 {
	if priceFen <= 0 {
		return 0
	}
	unit := PlanBaseUnit * planTierMultiplier(tierMask)
	if unit <= 0 {
		return 0
	}
	yuan := float64(priceFen) / 100
	tok := yuan / unit * 1e6
	// 向上取整到万位
	const step = 10000
	n := int64(tok)
	if n%step != 0 {
		n = (n/step + 1) * step
	}
	return n
}
