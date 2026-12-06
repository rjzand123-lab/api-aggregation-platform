// 多批次额度的聚合口径（2026-12-06 从 grantset.go 拆出）。
//
// ## 为什么单独成文件
//
// grantset.go 管「哪些批次有效、按什么顺序扣」（Active/sortFIFO/TierMask），
// 加入分项口径后它到了 267 行（超 240 死线）。拆分依据是职责：那边是
// **选择与排序**，本文件是**把已选出的批次压成一个标量**（合计、最晚到期、
// 最优惠模式）。
//
// 两者出错方式不同：选择错了会扣到不该扣的批次（资损），聚合错了只会
// 让展示数字不对（客诉）。分开后，改展示口径不必再动扣减逻辑。
package usergrant

import "time"

// Unlimited 是否存在「不限量」的有效批次
func (s *GrantSet) Unlimited(now time.Time) bool {
	for _, g := range s.Active(now) {
		if g.Unlimited() {
			return true
		}
	}
	return false
}

// RemainingTokens 有效批次的剩余 token 合计
//
// 返回值语义与 Grant.RemainingTokens 一致：
//
//	-1  不限量（存在任一不限量批次）
//	>=0 剩余合计
//
// 注意：这里把各批次剩余**相加**是安全的，因为每个批次的剩余是独立的
// （A 剩 200、B 剩 100万 → 合计 100万零 200）。A 到期后 A 从 Active()
// 里消失，合计自动变成 100万，不需要任何补偿逻辑。
//
// 分项批次的剩余是三项之和（见 Grant.RemainingTokens），因此这是**上界**
// 而不是可消费量：真实可用量由最紧的那一项决定。门禁一律走 Exhausted，
// 不要拿这个和做判定。
func (s *GrantSet) RemainingTokens(now time.Time) int64 {
	if s.Unlimited(now) {
		return -1
	}
	var sum int64
	for _, g := range s.Active(now) {
		if rem := g.RemainingTokens(); rem > 0 {
			sum += rem
		}
	}
	return sum
}

// TotalLimit 有效批次的额度上限合计（不限量时返回 0）
func (s *GrantSet) TotalLimit(now time.Time) int64 {
	if s.Unlimited(now) {
		return 0
	}
	var sum int64
	for _, g := range s.Active(now) {
		// 走 LimitTokens 而不是直接读 TokenLimit：分项包的上限是三项之和，
		// 单列只是镜像。镜像漏写时读单列会得到 0，而 0 在旧口径里
		// 等于「不限量」—— 聚合视图会把一份有上限的包显示成无限额度。
		if l := g.LimitTokens(); l > 0 {
			sum += l
		}
	}
	return sum
}

// TotalUsed 有效批次的已用合计
//
// 同理走 UsedTokens：分项包的已用是三项之和，只读单列会显示成 0。
func (s *GrantSet) TotalUsed(now time.Time) int64 {
	var sum int64
	for _, g := range s.Active(now) {
		if u := g.UsedTokens(); u > 0 {
			sum += u
		}
	}
	return sum
}

// LatestExpire 有效批次里**最晚**的到期时间（展示用：还能用到什么时候）
//
// 全部批次都永不过期（或没有有效批次）时返回空串 = 永不过期。
// 空串与「没有批次」在展示层由调用方用 exists 区分，不要混用。
func (s *GrantSet) LatestExpire(now time.Time) string {
	latest := ""
	for _, g := range s.Active(now) {
		if g.ExpireAt == "" {
			return "" // 有永不过期的 → 整体视为永不过期
		}
		if latest == "" || g.ExpireAt > latest {
			latest = g.ExpireAt
		}
	}
	return latest
}

// EarliestExpire 有效批次里**最早**的到期时间（展示用：哪一份最先失效）
func (s *GrantSet) EarliestExpire(now time.Time) string {
	earliest := ""
	for _, g := range s.Active(now) {
		if g.ExpireAt == "" {
			continue // 永不过期不参与「最早」
		}
		if earliest == "" || g.ExpireAt < earliest {
			earliest = g.ExpireAt
		}
	}
	return earliest
}

// BestDeductMode 有效批次里**最优惠**的扣费模式（系数最低的那个）
//
// 与 PriceFactor 的口径一致：取最低系数，不叠加相乘。
// 多份额度同时生效时，用户按最优惠的那份结算，避免「明明有白送额度
// 却按全价扣钱」的不合理结果。
func (s *GrantSet) BestDeductMode(now time.Time) DeductMode {
	best := DeductMode(-1)
	bestF := 2.0
	for _, g := range s.Active(now) {
		if f := g.DeductMode.RateFactor(); f < bestF {
			bestF = f
			best = g.DeductMode
		}
	}
	if best < 0 {
		return DefaultDeductMode
	}
	return best
}
