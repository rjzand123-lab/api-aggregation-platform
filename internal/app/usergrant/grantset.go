// 多批次额外额度集合（2026-11-25 改造）。
//
// 背景（需求原话）：
//
//	「赠送 7 天额度，用了一部分还剩 200，我又给他发放了新的额度」
//	→ 旧的那 200 应该在自己的到期日作废，新发的那份不受影响。
//
// 原实现是 user_extra_grants 上 user_id 唯一键 = 一个用户只能有一份，
// 再发一次就是**覆盖**（旧余量丢失、到期时间被重算），无法表达上面的语义。
//
// 改造后：一个用户可以有**多份**（user_extra_grant_batches 每份一行），
// 每份有自己的 tier_mask / token_limit / token_used / expire_at。
//
// 三条硬规则（本文件是唯一实现点）：
//
//	① 批次之间完全独立：A 到期只让 A 失效，B 照常可用
//	② 档位取并集：用户能用哪些档 = 所有「有效」批次档位的并集
//	③ 扣量按 FIFO：先到期的先扣，避免「先到期的没扣完就作废」的白送
//
// 「有效」的定义（四个条件同时成立）：
//
//	enabled = 1 且 未过期 且 未用尽
//
// 不满足的批次不参与档位并集，也不参与剩余量统计 = 自动回落。
package usergrant

import (
	"sort"
	"time"
)

// GrantSet 某用户的全部额外额度批次
//
// 刻意保留**全部**批次（含已失效的）而不是只留有效的：
// 管理端要能看到「这批已过期」「这批已用尽」的历史，用户端也要能展示
// 「你还有一份 3 天后到期」。过滤发生在 Active() 里，而不是在读库时丢掉。
type GrantSet struct {
	Grants []*Grant
}

// NewGrantSet 构造集合（nil 安全）
func NewGrantSet(list []*Grant) *GrantSet {
	return &GrantSet{Grants: list}
}

// Len 批次总数（含失效）
func (s *GrantSet) Len() int {
	if s == nil {
		return 0
	}
	return len(s.Grants)
}

// Active 当前**有效**的批次（enabled && 未过期 && 未用尽）
//
// 返回顺序按到期时间升序（先到期的在前，NULL 永不过期排最后），
// 这个顺序同时就是 FIFO 扣减顺序，调用方不要再自己排一遍。
func (s *GrantSet) Active(now time.Time) []*Grant {
	if s == nil || len(s.Grants) == 0 {
		return nil
	}
	out := make([]*Grant, 0, len(s.Grants))
	for _, g := range s.Grants {
		if g == nil || !g.Enabled {
			continue
		}
		if g.Expired(now) {
			continue
		}
		if g.Exhausted() {
			continue
		}
		out = append(out, g)
	}
	sortFIFO(out)
	return out
}

// sortFIFO 按「先到期先扣」排序：有 expire_at 的按时间升序，NULL（永不过期）排最后
//
// 永不过期排最后是刻意的：它永远不会失效，应该最后才被消耗，
// 否则「有限期的那份还没用完就作废了」= 白送。
func sortFIFO(list []*Grant) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		ae, be := a.ExpireAt == "", b.ExpireAt == ""
		if ae != be {
			return !ae // 有到期时间的排前面
		}
		if ae && be {
			return a.ID < b.ID // 都永不过期：按创建顺序
		}
		if a.ExpireAt != b.ExpireAt {
			return a.ExpireAt < b.ExpireAt // 字符串即时间序（YYYY-MM-DD HH:MM:SS）
		}
		return a.ID < b.ID
	})
}

// TierMask 当前有效批次的档位**并集**（无有效批次返回 0 = 回落）
//
// 这是「额度解锁哪些档位」的唯一口径。批次之间是并集而不是取某一份：
// 用户持有「高级」和「付费」两份额度时，两个档都该能用。
func (s *GrantSet) TierMask(now time.Time) int {
	mask := 0
	for _, g := range s.Active(now) {
		mask |= g.TierMask
	}
	return mask
}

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
		if g.TokenLimit > 0 {
			sum += g.TokenLimit
		}
	}
	return sum
}

// TotalUsed 有效批次的已用合计
func (s *GrantSet) TotalUsed(now time.Time) int64 {
	var sum int64
	for _, g := range s.Active(now) {
		if g.TokenUsed > 0 {
			sum += g.TokenUsed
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

// Aggregate 把有效批次合成一份「虚拟单份」，供展示与既有单份逻辑复用
//
// 为什么需要它：项目里已有 20+ 处调用 a.UserGrant(uid) 拿单份做展示/判断，
// 逐处改成多份会引入大量回归风险。这个聚合视图让那些调用点**行为不变**：
//
//	TokenLimit  有效批次上限之和（任一不限量 → 0 = 不限量）
//	TokenUsed   有效批次已用之和
//	TierMask    有效批次档位并集
//	ExpireAt    最晚到期时间（空 = 永不过期）
//	DeductMode  最优惠的扣费模式
//
// 关键：聚合是**只读视图**，不要拿它去 Save（Save 会写出一个假的单份记录）。
// 记账必须走 GrantSet 的 FIFO 扣减，不能对聚合视图 AddUsed。
//
// 无有效批次时返回 nil（与「没有额度」同义，调用方已有的 nil 判断继续生效）。
func (s *GrantSet) Aggregate(now time.Time) *Grant {
	act := s.Active(now)
	if len(act) == 0 {
		return nil
	}
	out := &Grant{
		// ID 取第一个批次的 id：仅用于「有值」判断，不代表某一具体批次
		ID:         act[0].ID,
		UserID:     act[0].UserID,
		TierMask:   s.TierMask(now),
		TokenLimit: s.TotalLimit(now),
		TokenUsed:  s.TotalUsed(now),
		DeductMode: s.BestDeductMode(now),
		ExpireAt:   s.LatestExpire(now),
		Enabled:    true,
	}
	return out
}

// HasRelay 有效批次里是否有「反代」权限（bit4）
func (s *GrantSet) HasRelay(now time.Time) bool {
	return s.TierMask(now)&RelayBit != 0
}
