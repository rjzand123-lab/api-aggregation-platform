// 额度包「是否可用」的判定（2026-12-11 从 billingchannel.go 拆出）。
//
// ## 为什么单独成文件
//
// billingchannel.go 加入谷价版时段过滤后到 276 行，超 240 死线。拆分依据是
// 职责：那个文件回答「这一次走哪条通道、各自扣多少」，本文件只回答
// **「用户此刻到底有没有能用的包」**。
//
// 两者是「结论」与「前提」的关系：通道选择、余额门、自动模式的三段顺序
// 全都建立在本文件的判定上，但判定的规则（哪些批次算可用、时段怎么过滤）
// 与通道规则（先花谁的钱）改动频率完全不同。
//
// ## 核心不变式：判定必须时段感知
//
// 谷价版包在高峰时段一分额度都不能扣（usergrant.PeakNone）。判定若把它
// 算「可用」，扣减时会被夹到 0，整份用量变成 Leftover，而
// settleUncoveredTokens 在「用完即停」下不扣钱 —— 白送。完整推理见
// HasUsableTokenPlan 的注释。
package app

import (
	"time"

	"aiapigo/internal/app/usergrant"
)

// HasUsableTokenPlan 该用户当前是否有**任一可用**的 Token Plan
//
// 「可用」= 启用中 且 未过期 且 未用尽 且 **当前时段真的能用**，
// 与 usergrant.GrantSet.Active() 的口径一致，另叠加时段过滤。
//
// 返回 false 的情形包含：从没买过、买过但全过期、买过但全用尽、
// 以及**现在正是高峰时段而手上的包只有谷价版**。四种情形对余额门
// 是同一个答案：你现在没有可用包，去看余额（或「只用额度包」模式
// 直接拒绝）。
//
// ## 为什么必须时段感知（2026-12-11，漏钱 bug 的根因）
//
// 谷价版包在高峰时段一分额度都不能扣（usergrant.PeakNone）。如果这里
// 还把谷价包算「可用」：
//
//	只用额度包模式 → 余额门放行 → 扣减时全部被夹到 0 →
//	整份用量变成 Leftover → settleUncoveredTokens 按「用完即停」不扣钱
//	＝ 白送
//
// 所以「可用」必须随当前时段变化：高峰时谷价包不算可用，让通道自然
// 落到余额（如果有钱且密钥允许）或每日免费额度（配置了的话）。
//
// 两个调用点：余额门（billing_part3.go 的第 ③ 条放行）与通道选择。
// 放这里而不是 billing_part3.go：它回答的是「通道」问题，而余额门
// 只是它的一个消费者；放在门那边会让「通道」这个概念散落在两个文件。
func (a *App) HasUsableTokenPlan(userID int) bool {
	return a.hasUsablePackageAt(userID, a.BillingIsPeak(nil))
}

// HasUsableValleyOnly 高峰时段该用户是否**只有**谷价版包（其余包都被
// 时段过滤掉了）——即本次调用从包通道被「挤」到余额或拒绝。
//
// 仅在渲染响应头提示用：用户需要知道「为什么我的包没用上」。
// 判据与 hasUsablePackageAt 完全同源，只是把「有没有可用包」换成
// 「可用包是否存在且全是谷价版」。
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
		return true
	}
	return false
}

// HasPausedTokenPlan 该用户是否有「被自动暂停」的额度包（2026-12-07）
//
// ## 为什么单独一个判定而不是并进 HasUsableTokenPlan
//
// 「有可用包」与「有包但被我们停了」是两种完全不同的处境：前者放行，
// 后者必须给出**可解释的拒绝理由**。并进一个布尔值里，用户只会看到
// 「额度包已用完」——而他的额度其实还剩很多，那是最容易升级成客诉的
// 一种文案。
//
// 只统计「暂停但未过期」的批次：已经过期的包再谈暂停没有意义，
// 那会让一个半年前的旧包把用户永久锁在「异常使用」的提示里。
func (a *App) HasPausedTokenPlan(userID int) bool {
	if userID <= 0 {
		return false
	}
	now := a.Now()
	for _, g := range a.UserGrantSet(userID).Grants {
		if g == nil || !g.Paused || !g.Enabled || g.Expired(now) {
			continue
		}
		return true
	}
	return false
}
