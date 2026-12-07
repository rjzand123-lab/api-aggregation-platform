// 分项额度的判定方法（2026-12-06 从 grant.go 拆出）。
//
// ## 为什么这些方法必须改，且必须一起改
//
// 旧实现只有一条不变式：TokenLimit<=0 即「不限量」。分项包加入后这条
// 不变式会把**资损**直接放大：
//
//	分项包若只写 token_limit_hit/miss/out 而 token_limit 留默认 0
//	→ Unlimited() 返回 true → Exhausted() 永远 false
//	→ GrantSet.Active() 永不剔除它 → EffectiveTierMask 永远叠加该档位
//	→ 这个包**永远用不尽**，等于白送无限额度。
//
// 所以 Unlimited / Exhausted / RemainingTokens 三个方法必须**同时**改为
// 「先看分项，再看单列」。只改其中一两个，剩下的那个就会成为新的漏洞。
//
// ## 为什么三项额度为 0 的某一项按「无额度」而不是「不限量」处理
//
// 产品规则里三项额度按 90% / 8.5% / 1.5% 派生，正常包不会有 0 项。
// 出现 0 只有两种可能：脏数据，或落库方漏写。
// 若把 0 当「该分项不限量」，一次漏写就是**无限免费输出**（最贵的分项）；
// 当「无额度」则方向是「少放行」：包一进来就算用尽，立刻暴露为
// 「用户买了包却不能用」的可感知故障，而不是无声的资损。
//
// 唯一例外是三项**全为 0**：那是历史包（迁移只加列不回填，见
// app/migrate_grant_parts.go），必须回落旧单列口径，否则所有存量
// 额度会在升级瞬间集体失效。
package usergrant

import "math"

// Plan 分项售价（元/百万 tokens，锚模型 deepseek-flash 口径）
//
// 与跨模型折算规则（docs/token-plan/跨模型折算规则.md）里作为**分母**的
// 那三个数是同一组数，这里只用于把分项量折回「等价总量」这一件事
// （见 EquivalentTokens）。倍率本身不在这里算——倍率从 price_rules 现算，
// 落在这里会让两处口径漂移。
const (
	// PartPriceHit 缓存命中输入售价
	PartPriceHit = 0.05
	// PartPriceMiss 缓存未命中输入售价
	PartPriceMiss = 2.60
	// PartPriceOut 输出售价
	PartPriceOut = 8.80

	// PlanBasePrice 加权基础价，与当前三项拆分比例对齐
	//
	// ## 2026-12-07 从 0.2905 改为 0.316（比例 93/6/1 → 92/7/1）
	//
	// 0.398 = 0.05*90% + 2.60*8.5% + 8.80*1.5%，对应旧比例 90/8.5/1.5。
	// 拆分比例改成 93/6/1 后，若基准价不跟着改，EquivalentTokens 就
	// **不再等于原始 token 数**：
	//
	//	eq(93万, 6万, 1万) = (0.93*0.05 + 0.06*2.60 + 0.01*8.80)/0.398 * 100万
	//	                   = 729,899  ← 只有名义额度的 73%
	//
	// 后果：PolicyTotal 口径下「用尽」判定提前 27% 触发，用户跑满整个包
	// 时系统认为早已用尽。实测中级包 10 元：名义 65,876,153，eq 只有
	// 48,082,980。
	//
	// 需求方随后把成色定为 92/7/1（命中降一个点，未命中升一个点，输出不动），
	// 基准价必须同步：
	//
	//	0.92*0.05 + 0.07*2.60 + 0.01*8.80 = 0.046 + 0.182 + 0.088 = 0.316
	//
	// 使 eq 在基准成色下恰好等于原始 token 数（这个恒等关系是注释与
	// 代码共同依赖的前提）。
	//
	// 注意：改它**不影响** ratio = Deducted/total —— 基准价同时出现在
	// 分子与分母，会互相抵消。只影响「绝对量」的语义。
	//
	// 生产默认策略是 PolicyAnyPart（任一项用完即停），不读这个值；
	// 但切成 PolicyTotal 时就必须正确，不能等到切换当天才发现。
	PlanBasePrice = 0.316
)

// HasParts 本份额度是否走分项口径（三项额度全为 0 = 历史包，走单列）
//
// 判据只看**额度**列不看已用列：已用列单独非 0 说明是扣减过程留下的
// 中间态，不该因此把一份历史包判成分项包（那会让它突然按三项独立扣减，
// 比原来的单列扣法快得多，用户会看到额度莫名其妙消失）。
//
// 注：三项拆分比例 2026-12-06 从 90/8.5/1.5 改为 93/6/1，2026-12-07
// 又改为 92/7/1（见 internal/app/planmultiplier_tier.go）。本函数只判
// 「是不是分项包」，不涉及比例，所以口径变更不影响这里的判断。
func (g *Grant) HasParts() bool {
	if g == nil {
		return false
	}
	return g.TokenLimitHit > 0 || g.TokenLimitMiss > 0 || g.TokenLimitOut > 0
}

// PartLimit 三项额度（非分项包返回零值）
func (g *Grant) PartLimit() PartUsage {
	if g == nil {
		return PartUsage{}
	}
	return PartUsage{Hit: g.TokenLimitHit, Miss: g.TokenLimitMiss, Out: g.TokenLimitOut}
}

// PartUsed 三项已用（非分项包返回零值）
func (g *Grant) PartUsed() PartUsage {
	if g == nil {
		return PartUsage{}
	}
	return PartUsage{Hit: g.TokenUsedHit, Miss: g.TokenUsedMiss, Out: g.TokenUsedOut}
}

// PartRemain 三项剩余（各自钳到 >=0；非分项包返回零值）
//
// 三项**分开**返回而不是先求和：扣减要按分项各自推进，
// 先求和就丢掉了「哪一项还剩多少」这个唯一有用的信息。
func (g *Grant) PartRemain() PartUsage {
	if g == nil || !g.HasParts() {
		return PartUsage{}
	}
	l, u := g.PartLimit(), g.PartUsed()
	return PartUsage{
		Hit:  clampRemain(l.Hit, u.Hit),
		Miss: clampRemain(l.Miss, u.Miss),
		Out:  clampRemain(l.Out, u.Out),
	}
}

// clampRemain 剩余量（脏数据下 used>limit 时钳到 0，绝不返回负数）
func clampRemain(limit, used int64) int64 {
	if limit <= 0 {
		return 0
	}
	if rem := limit - used; rem > 0 {
		return rem
	}
	return 0
}

// LimitTokens 本份的额度上限（等价总量口径）
//
// 分项包取三项之和而不是读单列：单列只是镜像，落库方漏写镜像时
// 若读单列会得到 0（= 不限量），又是一次白送。分项列才是事实来源。
func (g *Grant) LimitTokens() int64 {
	if g == nil {
		return 0
	}
	if g.HasParts() {
		return g.TokenLimitHit + g.TokenLimitMiss + g.TokenLimitOut
	}
	return g.TokenLimit
}

// UsedTokens 本份的已用总量（与 LimitTokens 同量纲）
func (g *Grant) UsedTokens() int64 {
	if g == nil {
		return 0
	}
	if g.HasParts() {
		return g.TokenUsedHit + g.TokenUsedMiss + g.TokenUsedOut
	}
	return g.TokenUsed
}


// EquivalentTokens 把三项分项量折成「等价总量」（额度单位）
//
// ## 为什么需要这个换算
//
// 分项量彼此不可比：1 个输出 token 值 8.80 元/百万，1 个命中 token 只值
// 0.05 元/百万，差 176 倍。要把「没扣完的用量」报成一个标量交给上层
// 决定「是否转余额」，必须先有共同量纲。
//
// 口径取**加权基础价** PlanBasePrice（当前 0.316）：
//
//	等价总量 = (hit*0.05 + miss*2.60 + out*8.80) / PlanBasePrice
//
// 这不是随手凑的系数——它必须让「基准成色下的等价总量 = 原始 token 总数」，
// 否则包额度与售价的对应关系会漂移。这个恒等关系只能对**一种**比例成立：
//
//	PlanBasePrice = 0.398  → 90/8.5/1.5 恒等（2026-12-06 前的口径）
//	PlanBasePrice = 0.2905 → 93/6/1 恒等（2026-12-06 至 2026-12-07 的口径）
//	PlanBasePrice = 0.316  → 92/7/1 恒等（当前口径）
//
// 当前比例是 92/7/1，代入 920,000 / 70,000 / 10,000（合计 100 万）：
//
//	(46000 + 182000 + 88000) / 0.316 = 316000 / 0.316 = 1,000,000
//
// 改拆分比例时**必须同时改 PlanBasePrice**，否则恒等关系断裂。2026-12-06
// 就踩过一次：比例已改 93/6/1 而基准价仍是 0.398，导致 eq(全额) 只有
// 名义额度的 73%，PolicyTotal 口径下「用尽」提前 27% 触发。
func EquivalentTokens(u PartUsage) int64 {
	v := float64(u.Hit)*PartPriceHit + float64(u.Miss)*PartPriceMiss + float64(u.Out)*PartPriceOut
	return int64(math.Round(v / PlanBasePrice))
}
