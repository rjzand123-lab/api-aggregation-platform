// 分项额度的判定口径：不限量与剩余量（2026-12-06 从 grant_parts.go 拆出）。
//
// ## 为什么单独成文件
//
// 加入「用尽判定可切换」后 grant_parts.go 到了 290 行（超 240 死线）。
// 拆分依据是**语义层次**：
//
//	grant_parts.go        —— 分项额度是什么（字段口径、HasParts、PartLimit/Used/Remain）
//	本文件                —— 一份额度「还剩多少 / 算不算不限量」（展示与聚合的输入）
//	grant_exhaust.go      —— 一份额度「算不算用尽」（停摆语义，产品决策）
//
// 最后一层之所以要独立：它是唯一带**产品取舍**的判定，改它等于改产品规则；
// 而「还剩多少」是纯算术，不该跟着产品决策一起变。
package usergrant

// Unlimited 是否不限量
//
// 分项包**永远不是**不限量：三项都有上限，0 项按「无额度」处理
// （见 grant_parts.go 文件头：把 0 当不限量是一次漏写就无限免费输出）。
func (g *Grant) Unlimited() bool {
	if g == nil {
		return false
	}
	if g.HasParts() {
		return false
	}
	return g.TokenLimit <= 0
}

// RemainingTokens 剩余量；不限量时返回 -1
//
// ## 分项包为什么返回三项剩余之和
//
// 展示层问的是「还剩多少」，而分项包没有单一的「多少」——三份额度
// 互相不能顶替（命中额度不能拿去付输出）。求和是唯一能与单列口径
// 共存、且对用户单调下降的标量：任一项被扣，这个和就变小。
//
// 它是**上界**而不是可消费量：真实可用量由最紧的那一项决定。所以
// 展示文案要写「剩余额度」而不是「还能调用的 token 数」；精确判定
// 一律走 PartRemain / Exhausted，不要拿这个和做门禁。
//
// 注意它与 PolicyTotal 口径（见 grant_exhaust.go）不是同一个数：
// PolicyTotal 判据用的是**等价总量**（按分项售价加权），而这里为了与
// 历史包的单列口径保持同一量纲、且对展示层单调可比，取的是直接相加。
// 两者在基准成色下恰好一致，偏科时不同——这是刻意的，不要合并。
func (g *Grant) RemainingTokens() int64 {
	if g == nil {
		return 0
	}
	if g.HasParts() {
		rem := g.PartRemain()
		return rem.Hit + rem.Miss + rem.Out
	}
	if g.TokenLimit <= 0 {
		return -1
	}
	return clampRemain(g.TokenLimit, g.TokenUsed)
}
