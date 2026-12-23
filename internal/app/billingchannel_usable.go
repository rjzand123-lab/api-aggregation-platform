// 额度包可用性判定：哪些批次此刻能用于扣费（时段感知）。
package app

import (
	"time"

	"aiapigo/internal/app/usergrant"
)

// HasUsableTokenPlan 该用户当前是否有任一可用的 Token Plan。
// 「可用」= 启用、未过期、未用尽且当前时段允许；高峰时谷价包不算可用。
func (a *App) HasUsableTokenPlan(userID int) bool {
	return a.hasUsablePackageAt(userID, a.BillingIsPeak(nil))
}

// HasUsableTokenPlanForTier 该用户当前是否有覆盖指定档位的可用 Token Plan
//
// 与 HasUsableTokenPlan 的区别只有一个：必须覆盖调用档位（tier_mask 对应
// 的 bit 置位）。额度包只抵自己开的档位，高档包不能抵低档调用，反之亦然。
func (a *App) HasUsableTokenPlanForTier(userID, tier int) bool {
	if tier < 0 || tier > TierMax {
		return false
	}
	return a.hasUsablePackageAtTier(userID, a.BillingIsPeak(nil), tier)
}

// grantCoversTier 该批次是否覆盖指定档位（0..3）
func grantCoversTier(g *usergrant.Grant, tier int) bool {
	if g == nil || tier < 0 || tier > TierMax {
		return false
	}
	return g.TierMask&(1<<uint(tier)) != 0
}

// HasUsableValleyOnly 高峰时用户是否只有谷价包可用（用于响应头提示）。
func (a *App) HasUsableValleyOnly(userID int, now time.Time) bool {
	if userID <= 0 {
		return false
	}
	if !a.BillingIsPeak(nil) {
		return false
	}
	hasValley := false
	for _, g := range a.UserGrantSet(userID).Active(now) {
		if g == nil {
			continue
		}
		if g.PeakMode() == usergrant.PeakNone {
			hasValley = true
			continue
		}
		// 找到任何非谷价版的可用包：说明有别的包兜底，不算「只有谷价版」
		return false
	}
	return hasValley
}

// hasUsablePackageAt 某时刻下是否有**可用**的 Token Plan
//
// peak=true 表示当前是高峰时段：谷价版批次（PeakNone）不算可用。
// 峰值判定与扣减侧用同一个 BillingIsPeak，不会分叉——判定时刻认为
// 可用，扣减时刻一定也能扣，不会出现「门说可以、扣减夹到 0」。
func (a *App) hasUsablePackageAt(userID int, peak bool) bool {
	return a.hasUsablePackageAtTier(userID, peak, -1)
}

// hasUsablePackageAtTier 某时刻下是否有覆盖指定档位的可用 Token Plan
func (a *App) hasUsablePackageAtTier(userID int, peak bool, tier int) bool {
	if userID <= 0 {
		return false
	}
	// 必须用 Active() 而不是 Len()：Len 是「批次总数，含失效」
	// （见 usergrant/grantset.go:46）。用 Len 的话，一个买过一次、
	// 早已过期或用尽的用户会永远通过余额门 —— 等于把门彻底废掉。
	for _, g := range a.UserGrantSet(userID).Active(a.Now()) {
		if peak && g != nil && g.PeakMode() == usergrant.PeakNone {
			continue
		}
		if tier >= 0 && !grantCoversTier(g, tier) {
			continue
		}
		return true
	}
	return false
}

// HasPausedTokenPlan 该用户是否有被自动暂停且未过期的额度包。
func (a *App) HasPausedTokenPlan(userID int) bool {
	return a.HasPausedTokenPlanForTier(userID, -1)
}

// HasPausedTokenPlanForTier 该用户是否有覆盖指定档位且被自动暂停的额度包
func (a *App) HasPausedTokenPlanForTier(userID, tier int) bool {
	if userID <= 0 {
		return false
	}
	now := a.Now()
	for _, g := range a.UserGrantSet(userID).Grants {
		if g == nil || !g.Paused || !g.Enabled || g.Expired(now) {
			continue
		}
		if tier >= 0 && !grantCoversTier(g, tier) {
			continue
		}
		return true
	}
	return false
}
