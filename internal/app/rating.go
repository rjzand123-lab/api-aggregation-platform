// 贡献者体系：评级映射、密钥归属判定、平台服务费（2026-11-27）。
//
// 需求要点（逐条对应实现）：
//
//	① 只接受**免费/限量渠道**，不接受按量付费渠道
//	   → upstream_kind 字段 + 审核时拒绝 paid
//	② 源按 S/A/B/C/D 评级，S 最高、D 最低，按上游限流频率与速度人工判定
//	   → rating.go 的映射表
//	③ 贡献者调用自己贡献的账号：不扣额度包 token，只收平台服务费
//	   → IsOwnContributedKey + PlatformFeeFactor
//	④ 平台服务费 = 模型当时价格 × 0.1（有峰谷用峰谷价）
//	   → PlatformFeeFactor 返回 0.1，价格本身已按峰谷算好
//	⑤ 贡献者账号失效（上游没了/积分耗尽）→ 权益解除
//	   → RevokeKeyOwner，由定时扫描调用
package app

import "strings"

// RatingLevel 源评级的可取值（S 最高、D 最低）
//
// 为什么用字母而非数值：需求明确 S/A/B/C/D，且字母顺序（A<B<C<D）
// 与实际高低（S 最高、D 最低）相反，用数值存储容易在代码里判反。
// 字母直接存储、由本文件集中映射成数值，判定只走映射函数。
const (
	RatingS = "S"
	RatingA = "A"
	RatingB = "B"
	RatingC = "C"
	RatingD = "D"
)

// ratingRanks 评级 → 数值（越大越好）
//
// 越界/未知一律按 C（中间档）：这是「发多少额度」的判定，
// 未知值时既不能给最高（平台亏）也不能给最低（贡献者不满），
// 取中间值是唯一不需要额外解释的默认。
var ratingRanks = map[string]int{
	RatingS: 5,
	RatingA: 4,
	RatingB: 3,
	RatingC: 2,
	RatingD: 1,
}

// NormalizeRating 归一化评级输入（大小写、空白、非法值）
//
// 非法值回落 C 而不是报错：调用点既有「管理员手填」也有「库里的历史值」，
// 报错会让一个脏值卡住整个列表渲染。回落中间档并继续工作更稳。
func NormalizeRating(v string) string {
	switch trimUpper(v) {
	case RatingS:
		return RatingS
	case RatingA:
		return RatingA
	case RatingB:
		return RatingB
	case RatingC:
		return RatingC
	case RatingD:
		return RatingD
	}
	return RatingC
}

// RatingRank 评级 → 数值（未知按 C）
func RatingRank(rating string) int {
	if n, ok := ratingRanks[NormalizeRating(rating)]; ok {
		return n
	}
	return ratingRanks[RatingC]
}

// RatingFactor 评级 → 额度包倍率（相对基准档 C 的倍数）
//
// 需求：「管理员在后台配置一下，哪些免费源它的速度快一点，以及那种
// 限制机制比较低，就可以多给一点额度包」——即评级越高给得越多。
//
//	S → 2.0 倍基准
//	A → 1.5
//	B → 1.2
//	C → 1.0（基准）
//	D → 0.6
//
// 只用于「贡献礼包」的自动计算，不影响任何既有计费。
var ratingGrantFactors = map[string]float64{
	RatingS: 2.0,
	RatingA: 1.5,
	RatingB: 1.2,
	RatingC: 1.0,
	RatingD: 0.6,
}

// RatingGrantFactor 评级对应的礼包倍率
func RatingGrantFactor(rating string) float64 {
	if f, ok := ratingGrantFactors[NormalizeRating(rating)]; ok {
		return f
	}
	return 1.0
}

// PlatformFeeFactor 贡献者调用自己账号时的平台服务费系数
//
// 需求原话：「可以收0.1……假如说在我们平台的价格是多少，用那个价格去乘以0.1」
// → 即按平台当时价格（含峰谷）的 10% 收费。
//
// 为什么是常量而不是可配置：需求给了确定数值。若将来要按等级差异化，
// 改成读 settings 即可，调用点（BillingCharge）不用动。
const PlatformFeeFactor = 0.1

// UpstreamKind 上游渠道类型
const (
	// UpstreamKindFree 免费/限量渠道（唯一可接受）
	//
	// 需求：「我们只接受免费渠道以及限量渠道，不接受上游是付费的渠道。
	// 就是比如说像那种按量付费或者扣定包那一种，我们就不接受。」
	UpstreamKindFree = "free"
	// UpstreamKindPaid 按量付费渠道（拒绝）
	UpstreamKindPaid = "paid"
)

// UpstreamKindAccepted 该上游类型是否可接受为贡献
func UpstreamKindAccepted(kind string) bool {
	return trimLower(kind) == UpstreamKindFree
}

// trimUpper 去空白并转大写（评级输入归一化用）
func trimUpper(s string) string {
	return strings.ToUpper(strings.TrimSpace(s))
}

// trimLower 去空白并转小写（上游类型归一化用）
func trimLower(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}
