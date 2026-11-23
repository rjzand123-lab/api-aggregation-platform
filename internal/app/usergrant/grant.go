// Package usergrant 用户「额外额度」——把某个用户临时提升到更高档位并给出 token 用量封顶。
//
// 需求（2026-11-24）：免费用户也能临时用中级/高级/付费档的模型，中级用户能临时用
// 高级档，但**不是**指定某个模型，而是「该档位上存在的模型都能调」，只受 token 总量约束。
//
// 设计要点（为什么单独成包）：
//
//	原有等级体系（app.UserAllowedTierMask）一行都不改。额外额度只在**判定处**做并集叠加：
//	有剩余额度 → 掩码取并集；额度用尽/过期/关闭 → 并集自动消失 = 自动回落。
//	回落不是「改数据」而是「每次实时计算」，因此不存在需要补偿的中间态：
//	进程重启、并发、中途失败都不会卡在「掉了档位回不来」或「额度用完了还放行」。
//
// 三条硬约束（都在本包内收口）：
//
//	① 额度只增不减权限：并集结果永远是「原掩码 | 额外档位掩码」，绝不会缩小原权限
//	② 额度耗尽不阻断请求：超出档位的请求被拒时才回落，绝不打断用户已有的免费档调用
//	③ 记账必须归属到具体密钥：消耗要能回答「哪把密钥在花这份额度」
package usergrant

import (
	"strings"
)

// DeductMode 使用额外额度时的扣费模式
//
// 需求明确三种，默认半价（DeductHalf）：
//
//	DeductFree  不扣余额（纯白送）
//	DeductFull  照常扣全价
//	DeductHalf  只扣一半（按模型原价的 0.5 结算，峰谷按各自时段单价）
type DeductMode int

const (
	DeductFree DeductMode = 0
	DeductFull DeductMode = 1
	DeductHalf DeductMode = 2
)

// DefaultDeductMode 默认扣费模式（需求指定：默认半价）
const DefaultDeductMode = DeductHalf

// DefaultExpireDays 新建额外额度时的默认有效期天数（需求指定：默认 7 天）
const DefaultExpireDays = 7

// DeductModeName 扣费模式展示名
func DeductModeName(m DeductMode) string {
	switch m {
	case DeductFree:
		return "不扣余额"
	case DeductFull:
		return "照常扣费"
	case DeductHalf:
		return "半价扣费"
	}
	return "半价扣费"
}

// NormalizeDeductMode 宽松解析扣费模式（越界回落到默认半价）
func NormalizeDeductMode(v int) DeductMode {
	switch DeductMode(v) {
	case DeductFree, DeductFull, DeductHalf:
		return DeductMode(v)
	}
	return DefaultDeductMode
}

// RateFactor 扣费模式对应的价格系数
//
// 与等级折扣叠加时取**两者较低值**（需求：取最低值，不叠加相乘）。
func (m DeductMode) RateFactor() float64 {
	switch m {
	case DeductFree:
		return 0
	case DeductFull:
		return 1
	default:
		return 0.5
	}
}

// TierNames 档位展示名（与 app.TierName 保持一致，避免循环引用故本地保留一份）
var tierNames = []string{"免费", "中等", "高级", "付费"}

// RelayBit 额外额度里「反代」在掩码中的位（bit4 = 16）
//
// 与 app.TierRelayBit 必须一致。这里本地再定义一份是因为 usergrant 包
// 不能 import app（会循环引用），故以常量形式对齐，并在测试里断言相等。
const RelayBit = 1 << 4

// MaskTierNames 把档位掩码转成可读文案，如 6 → "中等+高级"、18 → "中等+反代"
//
// 反代（bit4）排在四档之后展示：它是「渠道类型」而非模型档位，
// 混在中间会让人误以为它是第五个模型等级。
func MaskTierNames(mask int) string {
	out := make([]string, 0, 5)
	for t := 0; t < len(tierNames); t++ {
		if mask&(1<<uint(t)) != 0 {
			out = append(out, tierNames[t])
		}
	}
	if mask&RelayBit != 0 {
		out = append(out, "反代")
	}
	if len(out) == 0 {
		return "无"
	}
	return strings.Join(out, "+")
}

// Grant 一条用户额外额度记录（对应 user_extra_grants 一行）
type Grant struct {
	ID         int
	UserID     int
	TierMask   int    // 额外开放的档位（bit0=免费 bit1=中等 bit2=高级 bit3=付费）
	TokenLimit int64  // token 总额度，0 = 不限量
	TokenUsed  int64  // 已用 token
	DeductMode DeductMode
	ExpireAt   string // 到期时间（站内时区 YYYY-MM-DD HH:MM:SS），空 = 永不过期
	Enabled    bool
}

// RemainingTokens 剩余 token；不限量时返回 -1
//
// 返回 -1 而不是极大值：调用方必须显式区分「不限量」与「刚好用完」，
// 用极大值会掩盖「额度实际已耗尽」的判定。
func (g *Grant) RemainingTokens() int64 {
	if g == nil {
		return 0
	}
	if g.TokenLimit <= 0 {
		return -1
	}
	rem := g.TokenLimit - g.TokenUsed
	if rem < 0 {
		return 0
	}
	return rem
}

// Unlimited 是否不限量
func (g *Grant) Unlimited() bool {
	return g != nil && g.TokenLimit <= 0
}

// Exhausted 额度是否已用尽
//
// 不限量（TokenLimit<=0）永远不算用尽。
func (g *Grant) Exhausted() bool {
	if g == nil {
		return true
	}
	if g.TokenLimit <= 0 {
		return false
	}
	return g.TokenUsed >= g.TokenLimit
}

// EffectiveTierMask 本次请求实际可用的档位掩码
//
// 这是「自动回落」的唯一实现点：
//   - 无授权 / 已关闭 / 已过期 / 已用尽 → 原样返回 baseMask（= 回落）
//   - 有剩余额度                     → baseMask | 额外档位（只增不减）
//
// 注意 Grant 为 nil 时必须返回 baseMask 而不是 0：超级密钥与未授权用户
// 走的都是这条路径，返回 0 会把他们的权限清零。
func (g *Grant) EffectiveTierMask(baseMask int, expired bool) int {
	if g == nil || !g.Enabled || expired || g.Exhausted() {
		return baseMask
	}
	return baseMask | g.TierMask
}

// GrantsExtraTier 该档位是否由「额外额度」开放（即超出原等级授权）
//
// 用于判定「本次调用是否消耗额外额度」，进而决定扣费系数。
// 语义：baseMask 未包含该 tier、而 effective 包含 → 属于额外额度带来的权限。
func GrantsExtraTier(baseMask, effectiveMask, tier int) bool {
	if tier < 0 || tier > 3 {
		return false
	}
	bit := 1 << uint(tier)
	return effectiveMask&bit != 0 && baseMask&bit == 0
}

// PriceFactor 本次请求的最终价格系数（等级折扣与额度折扣取最低）
//
// 参数：
//
//	levelFactor  等级折扣系数（1.0 原价 / 0.9 / 0.8 / 0.7 / 0.6）
//	grant        该用户的额外额度（可为 nil）
//	usedExtra    本次是否真的用到了额外档位
//
// 只有「确实用到额外档位」时才考虑额度折扣；普通请求只受等级折扣影响，
// 避免把白送的优惠顺手应用到用户本来就有权调用的模型上。
func PriceFactor(levelFactor float64, g *Grant, usedExtra bool) float64 {
	if levelFactor <= 0 {
		levelFactor = 1
	}
	if !usedExtra || g == nil {
		return levelFactor
	}
	// 取最低值（需求明确：不叠加相乘）
	if f := g.DeductMode.RateFactor(); f < levelFactor {
		return f
	}
	return levelFactor
}
