// 「每日免费额度是否真的为本次调用买单」的判定（2026-12-09 修）。
//
// ## 修的是什么
//
// 旧判据只问「这个人手上有没有一份没用完的日额度」。只要日额度还在，该用户
// 今天所有请求都被算成「用了免费额度」——于是后台把检测范围设成 0 也不起
// 作用，误伤记录照出。
//
// 实测（2026-12-09）：站长账号持有 1000 万当日额度（用了 0），实际消费走的是
// 01:49 买的付费包（已扣 73 万），请求仍被基线拦下。那份日额度只开 bit0，
// 而请求是最高档，按计费规则**根本轮不到它买单**。
//
// ## 真实口径
//
// 三份额度各管各的，扣减顺序见 usergrant.sortFIFO：
//
//	购买包 → 赠送包 → 每日免费额度
//
// 且每份只为自己开放的档位买单（TierMask）。所以「这次是不是日额度买单」=
// 按扣减顺序找到第一份能覆盖本档位、还有剩量的包，看它是不是日额度。
// 这与 ConsumeTier 的分配规则同源，不另立一套判据。
package app

// FreeDailyPaysFor 本次调用是否确实由「每日免费额度」买单
//
// tier 为实际使用的档位；-1 表示未知/不限，此时不按档位过滤。
// 用户没有任何可用包时返回 false（那种请求走余额通道，与日额度无关）。
func (a *App) FreeDailyPaysFor(c *Client, tier int) bool {
	if a == nil || c == nil || c.UserID == nil || *c.UserID <= 0 {
		return false
	}
	if tier < 0 || tier > 30 {
		tier = -1
	}
	// Active 已按扣减顺序排好（购买→赠送→每日，同组先到期先扣），
	// 不要再排一遍：排序口径只有 usergrant.sortFIFO 一处。
	for _, g := range a.UserGrantSet(*c.UserID).Active(a.Now()) {
		if g == nil {
			continue
		}
		if tier >= 0 && g.TierMask&(1<<uint(tier)) == 0 {
			continue
		}
		// 扣减顺序里第一份能覆盖本档位的包，就是这次的买单人
		return isDailyGrant(g)
	}
	return false
}
