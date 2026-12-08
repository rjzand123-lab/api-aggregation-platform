// 双通道计费：余额通道 vs Token Plan 通道（2026-12-04）。
//
// ## 需求原话
//
// 「额度包就等于 Token Plan」「Token Plan 就是直接进行调用消费的 Token，
// 而与余额无关」「如果走按量付费，那就是走余额通道，说白了我们就以后
// 划分为两条大通道，一道余额，一道 Token Plan」。
//
// ## 两条通道的分工
//
//	余额通道（按量付费）  扣 users.balance，单价按 price_rules
//	Token Plan 通道       扣 token_used，不动余额
//
// 两者互斥：一次请求只会走其中一条，不会「先扣包再扣钱」，也不会
// 「扣了包又扣钱」。这正是旧体系最大的毛病 —— 旧实现里额度包是
// 「折扣券 + 加速器」，钱照扣、包照扣，用户永远算不清自己花了什么。
//
// ## 为什么单独成文件
//
// logging_part3.go 已 182 行（目标线 200、死线 240），塞进通道判定会破线。
// 按职责拆：那个文件管「算出 cost 并落库」，本文件只回答
// 「这一次该走哪条通道、各自扣多少」。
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
// 判定口径与 freedaily.go 的 GrantFreeDaily 一致（那边用 users.level < LevelPaid
// 决定「发不发日额度」），两处必须同源——否则会出现「不给他发日额度、
// 却按免费用户锁死」或反过来的错配。
//
// ## 为什么用 Client 而不是 userID
//
// 等级挂在 c.User 快照上（buildClient 时从 users 表一并读出），
// 每请求不必再打一次库。超级密钥（未绑定用户）没有等级概念，
// 返回 false —— 它走管理员通道，不该被免费额度限制。
//
// ## 方向选择：判错一律「不是免费」
//
// 等级字段缺失/脏数据时 intOf 返回 0，而 0 就是 LevelFree —— 会被判成免费。
// 这里**刻意保持这个方向**：免费用户被误判成付费只是「少给限制」，
// 而付费用户被误判成免费会被锁死，那是客诉。所以宁可偏向免费。
// 真正的脏数据由 AdminUsers 的等级白名单（0..LevelMax）在写入侧拦住。
func (a *App) IsFreeUser(c *Client) bool {
	if c == nil || c.UserID == nil || *c.UserID <= 0 {
		return false
	}
	return intOf(c.User, "level") < LevelPaid
}

// HasUsableTokenPlan 该用户当前是否有**任一可用**的 Token Plan
//
// 「可用」= 启用中 且 未过期 且 未用尽，与 usergrant.GrantSet.Active()
// 的口径完全一致（直接复用它，不另写一套判定——两套判定迟早漂移）。
//
// 返回 false 的情形包含：从没买过、买过但全过期、买过但全用尽。
// 三种情形对余额门是同一个答案：你现在没有包，去看余额。
//
// 两个调用点：余额门（billing_part3.go 的第 ③ 条放行）与通道选择。
// 放这里而不是 billing_part3.go：它回答的是「通道」问题，而余额门
// 只是它的一个消费者；放在门那边会让「通道」这个概念散落在两个文件。
func (a *App) HasUsableTokenPlan(userID int) bool {
	if userID <= 0 {
		return false
	}
	// 必须用 Active() 而不是 Len()：Len 是「批次总数，含失效」
	// （见 usergrant/grantset.go:46）。用 Len 的话，一个买过一次、
	// 早已过期或用尽的用户会永远通过余额门 —— 等于把门彻底废掉。
	return len(a.UserGrantSet(userID).Active(a.Now())) > 0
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

// PickBillingChannel 决定本次请求走哪条通道
//
// ## 判定顺序（顺序本身是规则的一部分，不要重排）
//
//	⓪ 手动模式（计费方式=按量付费/只用额度包） → 固定通道（tab 说了算）
//	① 有可用额度包                              → Token Plan（购买/赠送/每日都算）
//	   只剩每日免费额度 + 用户选了「不用它」     → 余额
//	② 一份可用包都没有                          → 余额
//
// 免费模型的「两条通道都不走」由调用方处理（见 BillingCharge 的 freeModel 分支）。
//
// ## 为什么「额度包在前」（2026-12-08 需求原话）
//
// 「假如说手上有购买的额度包，就先走额度包，额度包走完了之后呢，
// 让他们自己选择使不使用初级包……反之的话就直接调用密钥所绑定档位」。
// 所以顺序是：付费包 →（用户选择）免费包 → 余额按密钥档位。
// 「是否用免费包」落在密钥字段 `free_daily_fallback`（默认用）。
//
// ## 为什么不再让「锁定档位」决定通道（2026-12-08 移除）
//
// 2026-11-27 起 `tier_locked` 兼任「这次走按量付费」，于是一个**权限**开关
// 偷偷改了**扣费口袋**——用户勾「锁定」本想限制能调哪些档位，结果连包都不用了。
// 这正是需求方感到「自动化不对劲」的根源。
//
// 现在权限归权限（EffectiveTierMask）、口袋归口袋（tab + 本函数）。
// 存量锁定密钥由 `MigrateBillingMode` 一次性写成「按量付费」，扣费口袋不变。
//
// ## 为什么「有包就用包」而不是「按档位判断」
//
// 旧实现按「源档位是否超出等级允许的档位」判断（UsedExtraTier）。
// 两级体系下付费用户的 BaseTierMask 是 15（全档位），这个判定永远返回 false
// —— 包将永远不会被扣，等于白送无限额度。所以判据必须按「有没有包」。
//
// 新判据对齐用户心智：**你买了包，就先花包里的量；包用完了，
// 按你自己选的去向（用免费额度 / 按量付费）继续。**
//
// ## 余额门必须与本函数同源
//
// 门（放不放行）与通道（从哪扣钱）各判一次，就会出现「门按包放行、
// 通道却扣余额」的资损形态（2026-12-05 user 22 事故）。所以 BillingGate
// 直接采用本函数的结论。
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
	// 2026-12-08 改口径（需求原话）：「假如说手上有购买的额度包，就先走额度包，
	// 额度包走完了之后呢，让他们自己选择使不使用初级包……反之的话就直接调用
	// 密钥所绑定档位」。于是：
	//
	//	有非每日的可用包            → 包（直到用完，档位按包的覆盖走）
	//	只剩每日免费额度 + 选择用它  → 包（这段锁初级档，见 auth_part2.go 的收窄）
	//	只剩每日免费额度 + 选择不用  → 余额（按密钥档位调用，从余额扣钱）
	//
	// **旧分支「锁定档位 → 余额」已移除**：它让一个权限开关偷偷决定扣费口袋，
	// 正是需求方感到「自动化不对劲」的根源。锁定档位的存量密钥已由
	// MigrateBillingMode 一次性改写成「按量付费」，升级前后扣费口袋一致。
	if a.HasUsableTokenPlan(*c.UserID) {
		if !c.FreeDailyFallback && a.onlyDailyTokenPlan(*c.UserID) {
			return ChannelBalance // 只剩免费额度、用户选了不用 → 直接按量付费
		}
		return ChannelTokenPlan
	}
	// ② 一份可用包都没有 → 余额。余额门再按「用完即停」开关决定放行还是拒绝。
	return ChannelBalance
}

// narrowToPrimaryTier 「只有初级档额度」时生效档位的收窄判定（2026-12-08）
//
// 纯函数，只回答一个问题：这次要不要把密钥的档位压到初级。
//
//	mask      密钥当前生效档位掩码（已含额度包与月卡叠加）
//	planMask  档位月卡带来的档位掩码（花钱买的，不参与收窄）
//	channel   本次请求实际会走的计费通道（见 PickBillingChannel）
//
// 三种返回：
//
//	有档位月卡（planMask≠0）   → 原样返回
//	走余额通道（按量付费）     → 原样返回：跨档调用是按量付费的卖点，
//	                             收窄等于让用户花了钱也调不到高档，
//	                             与商品承诺矛盾（2026-12-08 需求原话）
//	走 Token Plan（免费包）    → 返回 1（恰好初级）
//
// 为什么是「恰好初级」而不是 mask&1：只勾了最高档的密钥与 1 相与会变成
// 0 档 —— 连初级模型都调不到，与「免费用户仍可调初级」的规则相反。
func narrowToPrimaryTier(mask, planMask int, channel BillingChannel) int {
	if planMask != 0 || channel == ChannelBalance {
		return mask
	}
	return 1
}
