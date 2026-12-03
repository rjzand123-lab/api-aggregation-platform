// 额度包的「档位」取值（2026-12-03 计费体系改造）。
//
// 从 grantset.go 拆出：grantset.go 已 258 行（超 240 死线），再加这段
// 就会继续膨胀。拆分依据是职责——grantset.go 管「多批次的聚合与扣减」，
// 本文件只回答一个问题：「这些批次里，付费包能顶到哪一档」。
//
// ## 为什么限速要单独取「付费包的最高档位」
//
// 需求方 2026-12-03 口径（见 docs/计费体系改造设计.md）：
//
//	赠送包 → 能调高档模型，但限速**仍按用户原等级**（防白嫖刷量）
//	付费包 → 限速**按包内档位**（用户付了钱，就该爽用）
//
// 两者在权限上完全一样（都是 TierMask 并集），差别只在限速。因此这里
// 刻意只统计 kind=paid 的批次——把 gift 也算进来就等于取消了防白嫖。
//
// ## 「有效」的定义完全复用 Active()
//
// 不另写一套 enabled/过期/用尽判断：那正是本项目反复踩过的坑（各处口径
// 漂移，额度用完了还放行）。包失效后自动从 Active() 消失 → 这里返回 -1
// → 限速回落原等级，不需要任何补偿逻辑。
package usergrant

import "time"

// 额度包类型（kind 列，2026-12-03 新增）
//
// 赠送包与付费包在**权限**上完全相同（都是把 TierMask 并进用户可用档位），
// 唯一差别是**限速是否提升**（见 app/rpmtier.go 的 UserPaidGrantMaxTier）：
//
//	赠送包 → 能调高档模型，但限速仍按用户原等级（防白嫖刷量）
//	付费包 → 限速按包内档位（用户付了钱，就该爽用）
//
// 为什么默认 gift：存量数据全部是赠送，默认 paid 会让所有历史额度包
// 突然给用户提速，且事后无法反推哪些本该是付费的。
const (
	// GrantKindGift 赠送额度包：不提升限速档位
	GrantKindGift = "gift"
	// GrantKindPaid 付费额度包：限速按包内档位
	GrantKindPaid = "paid"
)

// NormalizeGrantKind 宽松解析额度包类型（任何无法识别的值一律回落 gift）
//
// 回落方向必须是 gift 而不是 paid：写错一个字（如 "Paid"）若被当成付费包，
// 用户会凭空获得更高的限速档位，而出错方（管理员/脚本）毫无察觉。
// 回落成赠送则最多是「限速没提升」，用户可感知、可反馈。
func NormalizeGrantKind(v string) string {
	switch v {
	case GrantKindPaid:
		return GrantKindPaid
	default:
		return GrantKindGift
	}
}

// GrantKindName 额度包类型的展示名
func GrantKindName(kind string) string {
	if NormalizeGrantKind(kind) == GrantKindPaid {
		return "付费"
	}
	return "赠送"
}

// MaskMaxTier 掩码里**最高**的档位序号（0..TierMaskMaxTier）
//
// 没有任何档位位时返回 -1（而不是 0）：0 是「初级档」这个真实档位，
// 用 0 表示「无」会让「没有付费包」与「付费包只有初级档」混为一谈。
//
// 只扫 0..TierMaskMaxTier 四位：额度包允许的位是 bit0-3（见 app.GrantMaskAll），
// bit4 是专享位（由贡献者身份派生，与额度无关）。存量脏数据若带 bit4，
// 这里直接忽略而不是当成「第 5 档」——那样会越界掉进 RPMLevelDefault 的
// 兜底分支，把最高档用户误降成初级限速。
func MaskMaxTier(mask int) int {
	for t := TierMaskMaxTier; t >= 0; t-- {
		if mask&(1<<uint(t)) != 0 {
			return t
		}
	}
	return -1
}

// PaidMaxTier 有效**付费**批次的最高档位（无付费包返回 -1）
//
// 只看 kind=paid：赠送包不参与限速提升（需求方明确，见文件头）。
//
// 多批次取**最高**而不是并集：限速是单一数值（每分钟几次），
// 没有「并集」的概念；持有多个付费包时按最宽松的那份算，
// 与「用户付了几份钱」的直觉一致。
func (s *GrantSet) PaidMaxTier(now time.Time) int {
	best := -1
	for _, g := range s.Active(now) {
		if !g.IsPaid() {
			continue
		}
		if t := MaskMaxTier(g.TierMask); t > best {
			best = t
		}
	}
	return best
}

// PaidTierMask 有效付费批次的档位并集（无付费包返回 0）
//
// 给展示层用（「你的限速当前按哪档走」），与 PaidMaxTier 同源。
func (s *GrantSet) PaidTierMask(now time.Time) int {
	mask := 0
	for _, g := range s.Active(now) {
		if g.IsPaid() {
			mask |= g.TierMask
		}
	}
	return mask
}
