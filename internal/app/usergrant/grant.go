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

// DeductMode 使用额外额度时的价格系数模式
//
// ## 它不决定「扣多少钱」，只决定「记多少账」（2026-12-06 澄清）
//
// 走 Token Plan 通道时**根本不扣余额**（见 app/billingchannel.go 的
// PickBillingChannel 与 logging_part3.go 的分流）：额度包用一分少一分，
// 用完为止。这一点由通道选择决定，与 DeductMode 无关。
//
// 那这个系数影响什么？只有一处——密钥的金额封顶累计：
//
//	quota_used += charged        // charged = 原价 × 系数
//
// 所以系数 < 1 会让「这把密钥累计花了多少钱」被算少，用户能跑更多量
// 才触顶。它调的是封顶的宽严，不是钱包的厚薄。
//
// ## 为什么默认改成 DeductFull（2026-12-06）
//
// 原本默认 DeductHalf。既然这条链路不扣钱，半价就失去了「让利」的
// 语义，只剩一个副作用：**封顶失真 50%**——用户设了「累计 ¥10 封顶」，
// 实际要跑出 ¥20 的价值才停。这不是让利，是让封顶这个保护机制失效。
//
// 三种取值保留，含义如下：
//
//	DeductFree  系数 0   封顶完全不累计（等于关掉封顶）
//	DeductFull  系数 1   封顶按真实价值累计（默认，唯一正确的封顶口径）
//	DeductHalf  系数 0.5 封顶按半价累计（历史值，存量数据仍在用）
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
//
// ## 这个系数乘在哪（决定它的实际影响范围）
//
// charged = 原价 × 系数，而 charged 在 Token Plan 通道里只用于
// 密钥封顶累计（quota_used）。**不从用户余额扣钱**。
//
// 与等级折扣叠加时取两者较低值（等级折扣目前恒为 1.0，见 level.go）。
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
	//
	// ## 为什么既要分项列又保留上面的单列（2026-12-06）
	//
	// 单列 TokenLimit/TokenUsed 有 20+ 处只读调用点（展示、封顶、门禁）。
	// 一次性全改成三项会让每处都得自己决定「怎么把三项压成一个数」，
	// 那正是本次要消灭的口径漂移。
	//
	// 约定（落库方必须遵守，判定方法已不依赖它）：
	//
	//	分项包写入时 TokenLimit = 三项之和，TokenUsed 随三项扣减同步累加。
	//
	// 单列因此成为分项的**镜像**：只读单列的旧调用点拿到的是「等价总量」，
	// 不会因为迁移到分项而突然读到 0（读到 0 会被 Unlimited 判成不限量）。
	//
	// ## 三项全 0 = 历史包
	//
	// 迁移只加列不回填（见 app/migrate_grant_parts.go），存量包三项保持 0，
	// 由 HasParts 判定后回落旧单列口径 —— 老包的扣减行为逐字不变。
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
	//
	// 只有「买商品发货」的批次才有值；管理员手工发放、每日赠送、卡密兑换
	// 的批次按定义没有订单，留空（库里写 NULL，不写空串——两种写法会让
	// 「是否已关联」的判据变成两套）。
	//
	// 用途只有一个：退款时按订单号找到「这笔钱买到的那份额度」，
	// 按它自己的已用比例折算可退金额（见 app/refund_batch.go）。
	// 空值的批次不参与自动折算，退款转人工核定。
	OrderNo string
	// ---------------------------------------------------------------- 输出防护
	//
	// 见 grant_pause.go：输出占本份额度 >= 0.6% 标记可疑（继续可用），
	// >= 1% 自动暂停（不参与扣减，额度与有效期一分不动）。
	//
	// 为什么状态位放在这里而不是另起一张表：它和 token_used 是同一份账的
	// 两个侧面，暂停与扣减必须在**同一个事务**里落库（见 guardPause）。
	// 另起一张表就要跨表事务，而跨表失败时的中间态「扣了但没暂停」
	// 没有任何日志能暴露。
	Paused       bool
	PauseAt      string // 暂停时刻（空 = 从未暂停）
	PauseReason  string // 暂停原因（自动暂停写固定文案，人工暂停可自填）
	PauseBaseOut int64  // 输出基线：恢复时抬到当时的 token_used_out
	Suspicious   bool   // 是否曾达到 0.6%（恢复时一并清除）
	SuspiciousAt string // 首次标记可疑的时刻
	// ---------------------------------------------------------------- 峰时用量
	//
	// 只对「峰谷各半版」生效（见 PeakCapped / peak_cap.go）：
	//
	//	峰时用量 <= 本份额度 × 50%
	//	谷时用量不受限，但总量仍受 token_limit 约束
	//
	// 为什么这条约束必须存在：均衡版的卖价是按「峰谷各半」的成本标定的
	// （PlanBaseUnitBalanced 0.15416）。若用户全在峰时跑，同一份额度的上游
	// 成本比标定时高 2 倍——包卖 10 元、成本 20 元，卖得越多亏得越多。
	// 全峰版（PlanBaseUnit 0.20561）没有这个约束，因为它本来就按全峰定价。
	TokenUsedPeak int64
}



// IsPaid 本份额度是否为付费包（空 Kind 按赠送处理，与列默认值一致）
func (g *Grant) IsPaid() bool {
	return g != nil && NormalizeGrantKind(g.Kind) == GrantKindPaid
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
