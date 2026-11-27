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
//
// 2026-11-27 校准：源档位只有 0-3 四档 → 初级/中级/高级/最高。
// 原名「专享」是错位的——它让人以为是第五档特权，实际就是最高档；
// 反代渠道（api_sources.tier=4）在权限与倍率上等同最高档。
//
// 必须与 app.TierName 的 0..3 逐字一致，否则后台与用户端会出现两套名字。
var tierNames = []string{"初级", "中级", "高级", "最高"}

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

// Grant 一份用户额外额度记录（对应 user_extra_grant_batches 一行）
//
// 一个用户可以有**多行**（多份独立额度，各自到期），因此这个结构代表
// 「一份」而不是「某用户的额度」。整体视角见 GrantSet。
type Grant struct {
	ID         int
	UserID     int
	TierMask   int    // 本份开放的档位（bit0=免费 bit1=中等 bit2=高级 bit3=付费 bit4=反代）
	TokenLimit int64  // token 总额度，0 = 不限量
	TokenUsed  int64  // 已用 token
	DeductMode DeductMode
	ExpireAt   string // 到期时间（站内时区 YYYY-MM-DD HH:MM:SS），空 = 永不过期
	Enabled    bool
	Remark     string // 备注：便于区分「哪一批是哪次赠送」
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
