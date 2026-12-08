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
