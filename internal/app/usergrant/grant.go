// Package usergrant 用户「额外额度」——把某个用户临时提升到更高档位并给出 token 用量封顶。
// 详细决策记录已移入知识库与提交说明。
package usergrant

// DeductMode 使用额外额度时的价格系数模式
// 详细决策记录已移入知识库与提交说明。
type DeductMode int

const (
	DeductFree DeductMode = 0
	DeductFull DeductMode = 1
	DeductHalf DeductMode = 2
)

// DefaultDeductMode 默认模式
//
// 2026-12-06 从 DeductHalf 改为 DeductFull：Token Plan 通道不扣余额，
// 系数只影响密钥封顶累计，半价会让封顶失真一半。
const DefaultDeductMode = DeductFull

// DefaultExpireDays 新建额外额度时的默认有效期天数（需求指定：默认 7 天）
const DefaultExpireDays = 7

// DeductModeName 扣费模式展示名
// DeductModeName 模式的展示名
//
// 措辞避开「扣费」二字：Token Plan 通道不扣余额，叫「扣费」会让用户
// 以为在花他的钱包。这里描述的是**封顶记账口径**。
func DeductModeName(m DeductMode) string {
	switch m {
	case DeductFree:
		return "不累计封顶"
	case DeductFull:
		return "按实价累计"
	case DeductHalf:
		return "按半价累计"
	}
	return "按实价累计"
}

// NormalizeDeductMode 宽松解析模式（越界回落到默认）
func NormalizeDeductMode(v int) DeductMode {
	switch DeductMode(v) {
	case DeductFree, DeductFull, DeductHalf:
		return DeductMode(v)
	}
	return DefaultDeductMode
}

// RateFactor 模式对应的价格系数
// 详细决策记录已移入知识库与提交说明。
func (m DeductMode) RateFactor() float64 {
	switch m {
	case DeductFree:
		return 0
	case DeductFull:
		return 1
	case DeductHalf:
		return 0.5
	}
	// 未知值按 1（照常）而不是 0.5：半价会让封顶失真一半，
	// 脏数据不该让保护机制悄悄失效
	return 1
}

// Grant 一份用户额外额度记录（对应 user_extra_grant_batches 一行）
//
// 一个用户可以有**多行**（多份独立额度，各自到期），因此这个结构代表
// 「一份」而不是「某用户的额度」。整体视角见 GrantSet。
type Grant struct {
	ID         int
	UserID     int
	TierMask   int   // 本份开放的档位（bit0=免费 bit1=中等 bit2=高级 bit3=付费 bit4=反代）
	TokenLimit int64 // token 总额度，0 = 不限量（分项包写三项之和，见下方 PartLimit）
	TokenUsed  int64 // 已用 token（分项包写三项已用之和）
	// ---------------------------------------------------------------- 分项额度
// 详细决策记录已移入知识库与提交说明。
	TokenLimitHit  int64 // 分项额度：缓存命中输入
	TokenLimitMiss int64 // 分项额度：缓存未命中输入
	TokenLimitOut  int64 // 分项额度：输出
	TokenUsedHit   int64 // 已用：缓存命中输入
	TokenUsedMiss  int64 // 已用：缓存未命中输入
	TokenUsedOut   int64 // 已用：输出
	DeductMode     DeductMode
	// Kind 本份额度是赠送还是付费（GrantKindGift / GrantKindPaid）
	//
	// 只影响**限速**：赠送包不提升限速档位，付费包按 TierMask 提升
	// （见 app/rpmtier.go）。权限、扣费模式、有效期与它无关。
	Kind     string
	ExpireAt string // 到期时间（站内时区 YYYY-MM-DD HH:MM:SS），空 = 永不过期
	Enabled  bool
	Remark   string // 备注：便于区分「哪一批是哪次赠送」
	// OrderNo 本批对应的在线支付订单号（pay_orders.out_trade_no）
// 详细决策记录已移入知识库与提交说明。
	OrderNo string
	// ---------------------------------------------------------------- 输出防护
// 详细决策记录已移入知识库与提交说明。
	Paused       bool
	PauseAt      string // 暂停时刻（空 = 从未暂停）
	PauseReason  string // 暂停原因（自动暂停写固定文案，人工暂停可自填）
	PauseBaseOut int64  // 输出基线：恢复时抬到当时的 token_used_out
	Suspicious   bool   // 是否曾达到 0.6%（恢复时一并清除）
	SuspiciousAt string // 首次标记可疑的时刻
	// ---------------------------------------------------------------- 峰时用量
// 详细决策记录已移入知识库与提交说明。
	TokenUsedPeak int64
}

// IsPaid 本份额度是否为付费包（空 Kind 按赠送处理，与列默认值一致）
func (g *Grant) IsPaid() bool {
	return g != nil && NormalizeGrantKind(g.Kind) == GrantKindPaid
}

// EffectiveTierMask 本次请求实际可用的档位掩码
// 详细决策记录已移入知识库与提交说明。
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

// ---- 合并自 grant_part2.go ----

// 本文件由 grant.go 按职责拆分而来（原文件超 200 行硬上限）。

// PriceFactor 本次请求的最终价格系数（等级折扣与额度折扣取最低）
// 详细决策记录已移入知识库与提交说明。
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
