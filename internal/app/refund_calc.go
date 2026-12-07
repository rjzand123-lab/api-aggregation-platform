// 退款金额的折算（纯函数，不碰数据库、不碰网络；2026-12-07）。
//
// ## 口径（产品 2026-12-07 定，三档）
//
//	完全未使用 → 全额可退
//	部分使用   → 只退未消耗部分（按额度比例折算金额）
//	已用完/已过期 → 不退（但审核界面仍显示剩余额度折多少钱，供人工判断）
//
// 三档都由「已消耗金额」一个数推出来：可退 = 实付 − 已消耗。
// 过期不单独处理——已过期且未使用只是人判断的理由，不是公式的分支；
// 公式只管「消耗了多少」，剩下的交给审核人（这正是留人工环节的意义）。
//
// ## 为什么按额度比例折算，而不是「重算调用成本」
//
// 订单标定的额度是这么来的（planmultiplier_tier.go 与商品定价脚本）：
//
//	token_limit = 售价 ÷ (0.1518 × 包倍率) × 1e6 × planBillPerRaw()（现为 ×1）
//
// 所以「按 token 比例折算」与「按标定公式反算」在数学上等价，而前者
// 不依赖任何常数：即使管理员手工改过 token_limit，比例法依然正确
// （它只看该批次自己的初始值与已用值）。
//
// 更关键的是 U（已用）里已经含了跨模型倍率（planBilledTokens 按模型加权），
// 贵模型用得多自然折掉更多钱，天然符合「贵的多扣、退得少」。
// 若改成「把调用逐条重算成本」，等于用另一套口径覆盖批次的记账口径，
// 两套口径一漂移就再也对不上账。
//
// ## 金额全程用分，浮点只出现在「比例」上且只舍入一次
//
// 分是整数，比例是 [0,1] 的无量纲数，用它乘分再四舍五入到整数分，
// 是这条链路上唯一允许出现的浮点乘法。绝不出现「元」的浮点，
// 也绝不做两次舍入（先算 ratio 再乘会引入第二次误差）。
package app

import (
	"math"

	"aiapigo/internal/app/usergrant"
)

// RefundBatchUsage 一个额度批次的用量摘要（折算比例的输入）
type RefundBatchUsage struct {
	// Parts 该批次是否走分项口径（三项额度列非全 0）
	Parts bool
	// Used / Limit 等价口径的已用与上限（分项包已按金额加权折算）
	Used  int64
	Limit int64
}

// RefundUsageOf 从批次读出折算用的用量摘要
//
// 两种包型的口径不同，必须分开算（口径见 refund_calc.go 文件头与
// usergrant/grant_parts.go）：
//
//	合计池包（三项额度全 0）→ 直接读 token_limit / token_used
//	分项包                → EquivalentTokens(三项)，金额加权
//
// 复用 usergrant 里的函数而不是在这里复制 0.05/2.60/8.80 三个单价：
// 单价与基准价会随定价口径调整（2026-12-06 就改过一次基准价），
// 复制一份必然在下次调整时漂移。
func RefundUsageOf(g *usergrant.Grant) RefundBatchUsage {
	if g == nil {
		return RefundBatchUsage{}
	}
	if g.HasParts() {
		return RefundBatchUsage{
			Parts: true,
			Used:  usergrant.EquivalentTokens(g.PartUsed()),
			Limit: usergrant.EquivalentTokens(g.PartLimit()),
		}
	}
	return RefundBatchUsage{Used: g.TokenUsed, Limit: g.TokenLimit}
}

// RefundConsumedFen 已消耗金额（分）与已用比例（百万分比）
//
// ok=false 表示**算不出来**（无批次 / token_limit 为 0 这类脏数据），
// 调用方必须走「人工核定金额」而不是拿一个猜出来的数去退款。
//
// 除零在这里被显式挡住：token_limit=0 在旧口径里意味着「不限量」，
// 拿它当分母会得到 +Inf，转成 int 是垃圾值，退出去就是资损。
func RefundConsumedFen(paidFen int, g *usergrant.Grant) (consumedFen int, usedPPM int, ok bool) {
	if paidFen <= 0 || g == nil {
		return 0, 0, false
	}
	u := RefundUsageOf(g)
	if u.Limit <= 0 {
		return 0, 0, false
	}
	used := u.Used
	if used < 0 {
		used = 0
	}
	// 脏数据（used > limit）按「已用完」处理：方向是少退，不是多退
	if used > u.Limit {
		used = u.Limit
	}
	// 一次乘除法 + 一次舍入：先算 ratio 再乘会多一次舍入误差
	consumed := int(math.Round(float64(paidFen) * float64(used) / float64(u.Limit)))
	ppm := int(math.Round(float64(used) * 1e6 / float64(u.Limit)))
	if consumed < 0 {
		consumed = 0
	}
	if consumed > paidFen {
		consumed = paidFen
	}
	return consumed, ppm, true
}

// RefundRefundableFen 可退金额（分）
//
// 实付 − 已消耗，再封顶到申请金额（用户只申请一部分时不能按全额退）。
// requestFen <= 0 表示「按可退金额全额申请」。
func RefundRefundableFen(paidFen, requestFen int, g *usergrant.Grant) (refundableFen, consumedFen, usedPPM int, ok bool) {
	consumedFen, usedPPM, ok = RefundConsumedFen(paidFen, g)
	if !ok {
		return 0, 0, 0, false
	}
	room := paidFen - consumedFen
	if room < 0 {
		room = 0
	}
	if requestFen > 0 && requestFen < room {
		room = requestFen
	}
	return room, consumedFen, usedPPM, true
}
