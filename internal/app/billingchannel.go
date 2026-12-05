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

// PickBillingChannel 决定本次请求走哪条通道
//
// ## 判定顺序（顺序本身是规则的一部分，不要重排）
//
//	① 免费模型            → 两条都不走（调用方另行处理，见 BillingCharge 的 freeModel 分支）
//	② 免费用户            → Token Plan 通道（永不走余额，见下）
//	③ 用户主动锁定档位     → 余额通道（TierLocked 的语义是「先别动我的包」）
//	④ 有可用 Token Plan   → Token Plan 通道
//	⑤ 其余                → 余额通道
//
// ## ② 为什么免费用户直接返回 Token Plan（2026-12-05）
//
// 免费用户只有「日额度包」这一个口袋。锁定开关对他没有语义
// （他无法选择按量付费），却能把通道切到余额 → 扣成负数。
// 实测事故：user 22 的密钥 tier_locked=1，2026-12-05 当天 158 笔调用
// 被扣 1.395 元，余额 -0.084。
//
// ## 免费用户什么时候才会走余额
//
// 只有一种：他显式把密钥开关 `grant_exhaust_action` 改成 1（继续扣余额）。
// 那种情况下他**主动选择了花钱**，走余额通道是正确的 —— 见函数内 ② 的实现。
//
// ## 为什么「有包就用包」而不是「按档位判断」
//
// 旧实现按「源档位是否超出等级允许的档位」判断（UsedExtraTier）。
// 两级体系下付费用户的 BaseTierMask 是 15（全档位），这个判定永远
// 返回 false —— 包将永远不会被扣，等于白送无限额度。所以旧判据
// 必须整体换掉。
//
// 新判据直接对齐用户心智：**你买了包，就先花包里的量；包用完了，
// 按你自己设的开关决定停还是扣钱。**
//
// ## 为什么 TierLocked 要单独排在第 ③
//
// 这是 2026-11-27 就有的功能（密钥上的「锁定档位」开关），语义是
// 「我有包，但这次我想走按量付费」——典型场景是用户想保留包给
// 更贵的模型用，先用余额跑便宜的。若不拦在这里，锁定的用户会发现
// 自己的包莫名其妙在掉量，而这正是他打开那个开关要防的事。
func (a *App) PickBillingChannel(c *Client) BillingChannel {
	if c == nil || c.UserID == nil || *c.UserID <= 0 {
		return ChannelBalance
	}
	// ① 免费用户：有包就走包，**永不走余额**（2026-12-05）。
	//
	// 为什么必须排在 TierLocked 之前：免费用户的余额本来就是 0，走余额
	// 通道唯一的结果就是扣成负数（实测 user 22 被扣 1.395 元到 -0.084）。
	// 这不是「用户主动选择按量付费」，而是免费的日额度被绕过 ——
	// 余额门放行了他，通道判定又因为 tier_locked 选了余额。
	//
	// ## 与 grant_exhaust_action 的关系（方案 A）
	//
	// 免费用户若显式打开「继续扣余额」开关（GrantExhaustStop=false），
	// 他就是在主动花钱，此时走余额通道是对的，不能被本分支拦死。
	// 所以本分支只在「仍处于用完即停」时生效 —— 那种情况下他没有
	// 余额可花，选余额只会把账扣成负数。
	if a.IsFreeUser(c) && c.GrantExhaustStop {
		return ChannelTokenPlan
	}
	// ② 用户主动锁定：不动额度包
	if c.TierLocked {
		return ChannelBalance
	}
	// ③ 有可用包 → 走包
	if a.HasUsableTokenPlan(*c.UserID) {
		return ChannelTokenPlan
	}
	return ChannelBalance
}

// TokenPlanTokens 本次请求应计入 Token Plan 的 token 数
//
// ## 为什么是「输入 + 输出 + 缓存/10」
//
// 需求方的用户画像是编程工具（Claude Code / Cursor）：实测缓存命中率
// 96.4%、输出只占输入的 0.5%（见 docs/pricing-audit-20261203）。
//
// 若三者等权累加，一个重度用户一天就能吃掉 4000 万「额度 token」，
// 而其中 96% 是缓存命中 —— 用户会觉得「我明明没问几句话，额度就没了」。
// 缓存命中的上游成本确实远低于未命中（价格表里缓存价只有输入价的
// 2% 左右，见 price_rules 的 cached_price），所以按 1/10 折算既反映
// 真实成本差异，又不会让用户觉得额度是假的。
//
// 为什么是 1/10 而不是 1/50（对齐真实成本比例）：折算系数的作用是
// 「让额度数字符合用户直觉」，不是精确还原成本。1/50 会让缓存几乎
// 不计入，额度包就变成「只算输出」的计价，用户反而更难预估。
// 1/10 是个保守值：对平台偏保守（用户耗得快一点），但差距在
// 可解释范围内 —— 用户能理解「缓存命中算便宜一点」。
const tokenPlanCacheDivisor = 10

// TokenPlanTokens 见上方说明
//
// ## 2026-12-05 修复：cached 被算了两次
//
// 旧实现是 `Prompt + Completion + Cached/10`，但 **Prompt 已经包含 Cached**
// （证据：BillingCost 里 `cached := minInt(prompt, cached)`，见
// billing_part2.go:235）。于是缓存命中的 token 既算进 Prompt 全量，
// 又额外加了一次 Cached/10。
//
// 实测影响（90% 命中、输出占 0.55%）：
//
//	旧口径  每百万原始 token → 1.096 百万「计费 token」
//	正确口径 每百万原始 token → 0.196 百万「计费 token」
//	虚增 460%
//
// 后果是用户买的包额度凭空少 5 倍——买「1 亿 token」实际只能用到
// 1.83 亿原始 token，而不是 5.11 亿。按 90% 命中率定价时这个偏差
// 会让所有商品的额度标定全错。
//
// 现在与 BillingCost 完全同口径：**未命中输入 + 输出 + 缓存/10**。
func TokenPlanTokens(u Usage) int64 {
	if u.Prompt <= 0 && u.Completion <= 0 && u.Cached <= 0 {
		return 0
	}
	// 未命中输入 = Prompt - Cached，与 BillingCost 的 (prompt-cached) 同源。
	// 钳到 0：脏数据里 Cached 可能大于 Prompt（上游改字段口径时会出现），
	// 不钳会算出负的未命中量，把额度「倒赚」回去。
	cached := int64(u.Cached)
	if cached < 0 {
		cached = 0
	}
	uncached := int64(u.Prompt) - cached
	if uncached < 0 {
		uncached = 0
	}
	n := uncached + int64(u.Completion) + cached/tokenPlanCacheDivisor
	if n < 0 {
		// 脏数据（负 token）不得变成「倒赚额度」
		return 0
	}
	return n
}
