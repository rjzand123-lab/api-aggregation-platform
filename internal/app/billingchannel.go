// 双通道计费：余额通道 vs Token Plan 通道（2026-12-04）。
//
// 详细决策记录已移入知识库与提交说明。
package app

// BillingChannel 本次请求的计费通道
type BillingChannel int

const (
	// ChannelBalance 余额通道：按量付费，扣 users.balance
	ChannelBalance BillingChannel = iota
	// ChannelTokenPlan Token Plan 通道：扣额度包的 token，不动余额
	ChannelTokenPlan
)

// String 通道名（日志与调试用，不要用于前端展示文案）
func (ch BillingChannel) String() string {
	if ch == ChannelTokenPlan {
		return "token_plan"
	}
	return "balance"
}

// IsFreeUser 该密钥所属用户是否为免费用户（level < LevelPaid）
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) IsFreeUser(c *Client) bool {
	if c == nil || c.UserID == nil || *c.UserID <= 0 {
		return false
	}
	// 2026-12-19：自用模式下不再按免费用户限制（无损切免费）
	if a.SelfUseModeOn() {
		return false
	}
	return intOf(c.User, "level") < LevelPaid
}

// PickBillingChannel 决定本次请求走哪条通道
//
// 详细决策记录已移入知识库与提交说明。
func (a *App) PickBillingChannel(c *Client) BillingChannel {
	if c == nil || c.UserID == nil || *c.UserID <= 0 {
		return ChannelBalance
	}
	// ⓪ 手动模式（2026-12-08）：密钥设置里的 tab 说了算，优先于下面四条自动规则。
	//
	// 为什么排在自动规则之前：这是用户自己的选择。此前「用哪个口袋」完全由系统算，
	// 用户能碰的只有「用完继续扣余额」与「锁定档位」两个勾选框——后者还兼着
	// 权限语义，一个控件干两件事，正是「自动化看起来不对劲」的根源。
	if ch, ok := forcedChannel(c.BillingMode); ok {
		return ch
	}
	// ① 有可用额度包就先走包 —— 含购买/赠送/每日，「额度包在前」是需求的默认顺序。
	//
	// 详细决策记录已移入知识库与提交说明。
	for _, stage := range c.AutoOrder {
		if a.stageUsable(c, stage) {
			return autoStageChannel(stage)
		}
	}
	// ② 三段都付不起（没包、没钱、也没有今日免费额度）→ 落到余额，
	// 由余额门给出「余额不足且没有可用额度包」的拒绝原因。
	return ChannelBalance
}

// narrowToPrimaryTier 「只有初级档额度」时生效档位的收窄判定（2026-12-08）
//
// 详细决策记录已移入知识库与提交说明。
func narrowToPrimaryTier(mask, planMask int, channel BillingChannel) int {
	if planMask != 0 || channel == ChannelBalance {
		return mask
	}
	return 1
}
