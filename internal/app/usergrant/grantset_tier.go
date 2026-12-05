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
	// GrantKindDaily 每日免费额度（2026-12-05 新增）
	//
	// 与 gift 的区别：gift 是「管理员手工送的」，daily 是「平台每天自动发的
	// 1000 万福利」。两者在计费上等价（都走 Token Plan、都不扣余额），
	// 但 daily 多一层语义：**它是判断「这个用户手上只有免费额度」的依据**。
	//
	// 需求原话：「给我们的免费额度包，用一种额外的定义名……如果在检测到
	// 额度包只有免费额度包的情况下，且密钥设置的开关是额度包用完不进行扣费，
	// 就是优先调用初级模型额度包。」
	//
	// 有了这个 kind，「只有免费包」就是一句确定性的判断：
	//
	//	Active() 里没有任何 kind=paid 的批次
	//
	// 不需要去比对 remark 前缀（free-daily: 是展示用的，不是判定依据），
	// 也不需要猜「这份包是不是日额度」。
	GrantKindDaily = "daily"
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
	case GrantKindDaily:
		return GrantKindDaily
	default:
		return GrantKindGift
	}
}

// GrantKindName 额度包类型的展示名
func GrantKindName(kind string) string {
	switch NormalizeGrantKind(kind) {
	case GrantKindPaid:
		return "付费"
	case GrantKindDaily:
		return "每日免费"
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

// OnlyFreeTier 该用户手上**只有初级档额度**（没有付费包、也没有高档包）
//
// 这是「优先调用初级模型额度包」的判定入口（2026-12-05 方案 A）。
//
// ## 需求原话
//
// 「只要检测到有这个包，且**没有其他高级的包**，就是没有付费买的包，
// 那就优先调用这个……只有没有付费的额度包，那么优先用初级模型额度包。」
//
// 两个条件都要满足，缺一不可：
//
//	① 没有任何 kind=paid 的批次      —— 没花钱
//	② 没有任何批次的档位超过 bit0    —— 手上也没有高档资源
//
// ## 为什么必须加条件 ②（否则会误锁管理员授权）
//
// 只判 ① 的话，管理员手工发给某人的「高级档赠送包」（kind=gift，
// tier_mask=4）会因为「不是付费包」而被判定成「只有免费额度」，
// 从而被锁死在初级档 —— 平台明确给的授权被静默收回，且无人察觉。
//
// 加 ② 之后语义精确：**手上一分钱没花、且没有任何高档包**，才锁初级。
// 管理员发了高档 gift 就不算「只有免费额度」，授权照常生效。
//
// ## 为什么用档位判断而不是只用 kind=daily
//
// 存量数据里 2026-12-05 之前发的日额度是 kind=gift（remark 为
// free-daily:YYYY-MM-DD）。若判据只认 kind=daily，这些存量用户当天
// 会因「没有任何 daily 包」而漏判 —— 但他们确实只有初级档资源，
// 应该被锁。用档位判断对新旧数据都成立，不依赖迁移是否跑完。
//
// ## 返回 false 的常见情形
//
//   - 有 paid 包（买过额度包/月卡）
//   - 有任何高档包（管理员赠送的高档 gift）
//   - 一个包都没有（Active 为空）—— 那种情况由余额门拦截，不是本函数的职责
func (s *GrantSet) OnlyFreeTier(now time.Time) bool {
	act := s.Active(now)
	if len(act) == 0 {
		return false // 没有包 ≠ 只有免费包
	}
	for _, g := range act {
		if g.IsPaid() {
			return false // 有付费包
		}
		if g.TierMask&^1 != 0 {
			return false // 有超过初级档的资源（如管理员发的高档 gift）
		}
	}
	return true
}

// HasDailyFree 当前是否有可用的每日免费额度
//
// 与 OnlyDailyFree 的区别：本函数只问「有没有日额度」，
// 不管他手上还有没有别的包。用于「日额度是否已用完」的提示文案。
func (s *GrantSet) HasDailyFree(now time.Time) bool {
	for _, g := range s.Active(now) {
		if NormalizeGrantKind(g.Kind) == GrantKindDaily {
			return true
		}
	}
	return false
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
