// 密钥计费方式（2026-12-08）：用 tab 标签把「按量付费」与「额度包」绑到密钥上。
//
// 详细决策记录已移入知识库与提交说明。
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
