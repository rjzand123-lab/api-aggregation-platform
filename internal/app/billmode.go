// 密钥计费方式（2026-12-08）：用 tab 标签把「按量付费」与「额度包」绑到密钥上。
//
// 需求原话：「密钥直接使用 tab 标签的形式绑定按量付费和额度包的形式，
// 意思就是说他如果要使用额度包就自己去切换，如果使用按量付费就自己去切换……
// 做好自动化切换的逻辑」「如果走按量付费，用户可以自己选择调用哪一个级别的，
// 反正多付费就行了」「如果说走额度包，那就纯走额度包」。
//
// 三档语义（列 client_keys.billing_mode）：
//
//	0 自动（默认）  有可用额度包就走包；包空了按「用完继续扣余额」开关决定停或扣余额
//	                 —— 即 2026-12-05 方案 A 的行为，存量密钥全部落这一档
//	1 按量付费      永远走余额，不看包；勾了哪一档就能调哪一档，跨档按倍率加价
//	                 （这就是「多付费就行」）
//	2 只用额度包    永远走包，绝不扣余额；包用完/过期就明确拒绝，让用户自己切回来
//
// 为什么单列一个文件：通道选择、余额门、档位收窄三处都要读「模式」，
// 而 billingchannel.go 已在 200 行目标线之上；枚举、钳位与文案集中在这里，
// 三处各写一份「magic number 1/2」迟早漂移。
package app

import (
	"strings"

	"aiapigo/internal/app/usergrant"
)

const (
	// BillingModeAuto 自动（默认）：按现有规则在两条通道间自动选择
	BillingModeAuto = 0
	// BillingModeBalance 按量付费：固定走余额通道
	BillingModeBalance = 1
	// BillingModePlan 只用额度包：固定走 Token Plan 通道
	BillingModePlan = 2
	// BillingModeCount 合法模式个数（入参钳位与前端 tab 数量共用）
	BillingModeCount = 3
)

// BillingModeOf 读密钥行的计费方式；列缺失/脏数据一律回落「自动」
//
// 回落方向刻意选「自动」而不是「按量付费」：自动是历史行为，
// 回落不会改变任何既有密钥的扣费口袋；反过来会让老密钥突然开始扣钱。
func BillingModeOf(key map[string]any) int {
	if key == nil {
		return BillingModeAuto
	}
	v, ok := key["billing_mode"]
	if !ok || v == nil {
		return BillingModeAuto
	}
	n := 0
	if s, isStr := v.(string); isStr {
		n = atoiSafe(s)
	} else {
		n = intOf(key, "billing_mode")
	}
	if n < BillingModeAuto || n >= BillingModeCount {
		return BillingModeAuto
	}
	return n
}

// ClampBillingMode 入参钳位（保存接口用）：越界一律写回「自动」
func ClampBillingMode(n int) int {
	if n < BillingModeAuto || n >= BillingModeCount {
		return BillingModeAuto
	}
	return n
}

// BillingModeName 模式名（日志与后台列表用，不要用于前端展示文案）
func BillingModeName(mode int) string {
	switch mode {
	case BillingModeBalance:
		return "balance"
	case BillingModePlan:
		return "plan"
	}
	return "auto"
}

// FreeDailyFallbackOf 读「付费包用完后是否继续用每日免费额度」；缺列/脏数据一律 true
//
// 回落方向必须是 true（用免费额度）：免费用户手上只有这一份包，回落成 false
// 会把他们全变成「按量付费」，而他们余额为 0 —— 每个请求都被余额门拒掉，
// 每天送的那份额度一次也用不上。
func FreeDailyFallbackOf(key map[string]any) bool {
	if key == nil {
		return true
	}
	v, ok := key["free_daily_fallback"]
	if !ok || v == nil {
		return true
	}
	if s, isStr := v.(string); isStr {
		return atoiSafe(s) != 0
	}
	return intOf(key, "free_daily_fallback") != 0
}

// AutoFallsBackToBalance 自动模式下用户选了「付费包用完直接按量付费」
//
// 这个读法同时是**花钱的授权**：余额门据此跳过「用完即停」那道拒绝。
// 否则用户明明选了按量付费，仍会被「用完即停」拦死 —— 两个开关互相打架。
func AutoFallsBackToBalance(c *Client) bool {
	return c != nil && c.BillingMode == BillingModeAuto && !c.FreeDailyFallback
}

// onlyDailyTokenPlan 该用户手上可用的包**只有每日免费额度**
//
// 用于「只剩免费额度时，是否还用它」的判定（见 PickBillingChannel）。
// 返回 false 的情形：一份可用包都没有；或其中任何一份不是 daily。
func (a *App) onlyDailyTokenPlan(userID int) bool {
	if userID <= 0 {
		return false
	}
	act := a.UserGrantSet(userID).Active(a.Now())
	if len(act) == 0 {
		return false
	}
	for _, g := range act {
		if g == nil {
			continue
		}
		if !isDailyGrant(g) {
			return false
		}
	}
	return true
}

// isDailyGrant 该批次是否「每日免费额度」
//
// 两种存法都要认：2026-12-05 起 kind=daily；更早的先是 kind=gift，
// 靠 remark 前缀 free-daily: 区分（见 freedaily.go 的 FreeDailyGranted）。
// 只认 kind=daily 会让存量用户的「只剩免费额度」判不出来 ——
// 结果就是他要不用不了免费额度，要不被当成有付费包而收窄错档。
func isDailyGrant(g *usergrant.Grant) bool {
	if g == nil {
		return false
	}
	if usergrant.NormalizeGrantKind(g.Kind) == usergrant.GrantKindDaily {
		return true
	}
	return strings.HasPrefix(strings.TrimSpace(g.Remark), "free-daily:")
}

// forcedChannel 手动模式 → 固定通道；自动模式返回 false（交给规则算）
func forcedChannel(mode int) (BillingChannel, bool) {
	switch mode {
	case BillingModeBalance:
		return ChannelBalance, true
	case BillingModePlan:
		return ChannelTokenPlan, true
	}
	return ChannelBalance, false
}
