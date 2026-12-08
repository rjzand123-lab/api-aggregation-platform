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
//	enabled = 1 且 未过期 且 未用尽 且 未被暂停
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
		// 被暂停的批次不参与任何扣减与权限并集（2026-12-07）。
		//
		// 刻意**不**把它算进 Exhausted：暂停是可恢复的人工状态，
		// 而「已用尽」是终态。两者混成一个判据时，后台无法区分
		// 「他的包用完了」与「他因为输出异常被我们停了」——
		// 前者要卖新包，后者要核实后恢复，处理方式完全不同。
		if g.Paused {
			continue
		}
		out = append(out, g)
	}
	sortFIFO(out)
	return out
}

// sortFIFO 扣减顺序：**先按包的来源**（购买 → 赠送 → 每日免费），同组内再按「先到期先扣」
//
// ## 为什么来源排在时间之前（2026-12-08）
//
// 需求原话：「如果说走额度包那边，那肯定是先消耗购买的，然后再消耗每天的」。
//
// 纯「先到期先扣」会让每日免费额度（每天 23:59 到期）**永远排在最前**，
// 于是用户花钱买的包今天一天都没被碰，免费额度先被吃掉 —— 买包的钱等于白花，
// 「到期作废」的风险还全落在付费包上。
//
// 同组内仍是旧规则：按到期时间升序、永不过期排最后、同一时间按创建顺序。
// 永不过期排最后是刻意的：它永远不会失效，应该最后才被消耗，
// 否则「有限期的那份还没用完就作废了」= 白送。
func sortFIFO(list []*Grant) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if ka, kb := kindPriority(a), kindPriority(b); ka != kb {
			return ka < kb // 先花买的，再花送的
		}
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

// kindPriority 扣减优先级（数值小的先扣）
//
// 购买包必须最前：它是用户真金白银买的，先扣完才不会因为日额度排在前面
// 而原封不动地过期作废。赠送包居中，每日免费额度最后 —— 日额度每天清零重置，
// 晚一天用掉也不会「浪费」用户的钱。
func kindPriority(g *Grant) int {
	if g == nil {
		return 3
	}
	switch NormalizeGrantKind(g.Kind) {
	case GrantKindPaid:
		return 0
	case GrantKindGift:
		return 1
	case GrantKindDaily:
		return 2
	}
	return 3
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
// 分项批次（HasParts）在 TokenLimit/TokenUsed 上取三项之和，与单列同量纲；
// 三项明细**不在这里聚合** —— 把多份包的三项各自相加会暗示「A 包的命中
// 额度可以补 B 包的输出额度」，而扣减是按批次独立推进的，那种合并并不存在。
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
