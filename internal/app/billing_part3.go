// 本文件由 billing.go 按职责拆分而来（原文件超 200 行硬上限）。
//
// 职责：**余额门**——请求发出前判断「这个人现在能不能发请求」。
// 通用数字工具（floatOf / roundTo 等）已拆到 numberutil.go。
package app

// BillingGate 请求前余额门。返回 nil 放行，否则返回错误描述。
//
// 三道判定**必须互相独立**（2026-11-29 修复，2026-12-05 方案 A 定稿）：
//
//	① 密钥级消费封顶 quota_limit —— 密钥自己的属性，不受任何开关影响
//	② 额度包用尽后的行为         —— 用完即停（默认）或继续扣余额（用户显式打开）
//	③ 用户余额不足拦截           —— 由 billing_enforce 开关控制
//
// ② 必须排在 ③ 之前，且**不看余额**：额度包用完之后，余额再多也不自动接管。
// 排在后面的话，充值就成了绕过「用完即停」的后门 —— 而需求明确要求
// 「即便充钱也不行，必须要把开关打开继续扣余额才行」。
//
// ② 的判据是「有没有可用包」而不是「是不是免费用户」：开关语义是
// 「我的包用完之后怎么办」，与等级无关。差别只在默认值（全部默认 stop）。
//
// 历史缺陷：旧实现把 ① 写在 ② 的短路判断之后
//
//	if !a.BillingEnforced() || BillingUserID(c) <= 0 { return nil }
//	... 余额检查 ...
//	... quota_limit 检查 ...
//
// 于是管理员为了「让欠费用户继续用」关掉 billing_enforce=0 时，
// 所有密钥的消费封顶也一起失效 —— 用户可以无限花钱，这正是本次修复的缺陷。
//
// 关于 BillingUserID(c) <= 0（超级密钥未绑定用户）：quota_limit 存在
// client_keys 上，是**密钥级**属性，与「这个密钥属于哪个用户」无关；
// 超级密钥同样可能被管理员设了封顶，所以它也必须受 ① 约束，
// 不能因为「未绑定用户」就跳过封顶检查。
func (a *App) BillingGate(c *Client) *GateError {
	if c == nil {
		return nil
	}
	// ① 密钥级消费封顶：不受 billing_enforce 与用户绑定状态影响
	limit := floatOf(c.Key, "quota_limit")
	if limit > 0 && floatOf(c.Key, "quota_used") >= limit {
		return &GateError{
			Code:    403,
			Type:    "quota_exceeded",
			Message: "本密钥累计消费已达上限 " + FmtMoney(limit, 4) + " 元，如需继续请联系管理员调整",
		}
	}
	// ② 额度包用尽后的行为（2026-12-05 方案 A）：**用完即停** vs 继续扣余额。
	//
	// ## 需求原话
	//
	// 「密钥加一个开关，用完即停或者继续扣余额。免费用户默认停止，
	// 也就是说每天送的用完了就自动停，即便充钱也不行，必须要把开关
	// 打开继续扣余额才行。」
	//
	// ## 规则
	//
	//	有可用包（日额度或付费包）        → 放行，走 Token Plan
	//	没有可用包 且 GrantExhaustStop   → 拒绝（**不看余额**）
	//	没有可用包 且 !GrantExhaustStop  → 放行，落到下面的余额判定
	//
	// ## 为什么「没有可用包就停」不看余额
	//
	// 这是本方案的核心：额度包用完之后，**余额再多也不自动接管**。
	// 用户必须显式把密钥开关改成「继续扣余额」，才会落到余额通道。
	// 若这里看余额，充值就成了绕过「用完即停」的后门 ——
	// 而需求明确要求「即便充钱也不行」。
	//
	// ## 为什么对免费用户和付费用户一视同仁
	//
	// 旧实现只给免费用户加这道门。但开关的语义是「我的包用完之后怎么办」，
	// 与用户等级无关：付费用户的额度包用完了，同样该按他自己的设置处理。
	// 差别只在**默认值**：所有密钥默认 stop（见 migrate_keyprefs.go），
	// 所以免费用户天然「用完即停」，付费用户想继续花钱就自己打开开关。
	// ## 2026-12-06 修：门的放行口径必须与**实际扣钱的通道**一致
	//
	// 旧实现只看「有没有可用包」就放行，完全不看通道会走哪条。于是：
	//
	//	TierLocked 密钥（通道=余额，语义是「别动我的包」）+ 有包
	//	→ 门按包放行 → 请求成功 → 扣余额 → 余额为 0 时扣成负数
	//
	// 通道选余额、门却按包放行，两条规则各自都对，拼起来就是资损
	// （与 2026-12-05 user 22 那次事故同一形态）。
	//
	// 现在直接用 PickBillingChannel 的结论：**通道是包、且包真的能用**才放行；
	// 其余情况一律继续往下按余额判定。这样「门放行的理由」与「扣费的口袋」
	// 永远是同一个，不会再出现两边各判一次的机会。
	//
	// 免费用户不受影响：他们的通道恒为 TokenPlan（见 PickBillingChannel ①），
	// 只要有可用包就仍然放行。
	channel := a.PickBillingChannel(c)
	// 手动「只用额度包」（2026-12-08）：没有可用包就直接拒绝，且必须说清楚。
	//
	// 不能落到下面的余额判定：该模式的承诺是「绝不扣余额」，静默转成扣钱
	// 等于违约（与「用完即停」用户的资损方向完全相反）。
	// 文案要给出下一步动作——用户自己就能切回「自动」或「按量付费」。
	if channel == ChannelTokenPlan && c.BillingMode == BillingModePlan && !a.HasUsableTokenPlan(*c.UserID) {
		return &GateError{
			Code: 402,
			Type: "grant_exhausted_stopped",
			Message: "本密钥设置为「只用额度包」，但额度包已用完或已过期。" +
				"请购买/领取新的额度包，或在密钥设置里把计费方式切换为「自动」或「按量付费」",
		}
	}
	if channel == ChannelTokenPlan && a.HasUsableTokenPlan(*c.UserID) {
		return nil
	}

	// ②.五 额度包被自动暂停（2026-12-07）
	//
	// 必须排在「用完即停」之前：被暂停的包额度往往还剩很多，
	// 报「额度包已用完」是事实错误，用户会拿额度截图来质问。
	//
	// 也不落到余额通道：暂停是**安全处置**，不是「这个口袋空了」。
	// 若允许它悄悄转成扣余额，用户会以为包还能用（只是在花钱），
	// 而我们既没收到审核结论、也没留下任何他能看懂的解释。
	//
	// 文案由需求方给定，逐字使用：它同时承担「说明发生了什么」与
	// 「告诉他去找谁」两件事——管理员不会实时在线，这一点必须写出来。
	//
	// 两个例外（都必须有，否则会误伤）：
	//
	//	① TierLocked 密钥：语义就是「别动我的额度包，走余额」，
	//	   这种密钥本来就没在用包，按暂停拒绝等于把「我不花你的额度」
	//	   这个选择也一起否掉了。
	//	② 用户手上还有**另一份**可用的包：他本来就该继续用。
	//	   实测有用户同时持有日额度 + 付费包，只有付费包越线——
	//	   按账号整体挡住属于误伤。
	if c.BillingMode != BillingModeBalance && !AutoFallsBackToBalance(c) &&
		!a.HasUsableTokenPlan(*c.UserID) && a.HasPausedTokenPlan(*c.UserID) {
		return &GateError{
			Code: 403,
			Type: "grant_paused",
			Message: "检测到可能存在异常使用，已将额度包暂停。后续将由管理员进行审核。" +
				"由于管理员不会时时刻刻查看，请通过渠道联系管理员。",
		}
	}

	// 「按量付费」不看「用完即停」：那个开关管的是额度包，而这条密钥根本不用包。
	// 「自动 + 付费包用完直接按量付费」同理 —— 那是用户显式选择了花钱。
	if c.GrantExhaustStop && c.BillingMode != BillingModeBalance && !AutoFallsBackToBalance(c) {
		return &GateError{
			Code: 402,
			Type: "grant_exhausted_stopped",
			Message: "额度包已用完，本密钥设置为「用完即停」。" +
				"如需继续使用，请在密钥设置里把「额度用尽后」改为「继续扣余额」，或购买新的额度包",
		}
	}

	// ③ 用户余额不足拦截：开关关闭或超级密钥（未绑定用户）时放行
	if !a.BillingEnforced() || BillingUserID(c) <= 0 {
		return nil
	}
	balance := floatOf(c.User, "balance")
	if balance > 0 {
		return nil
	}

	// ④ 已合并进 ②（2026-12-05 方案 A）。
	//
	// 旧实现这里还有一条「余额为 0 但有可用 Token Plan 就放行」。
	// 方案 A 把「有可用包」整体提到 ② 判定，本分支因此恒不成立
	// （走到这里时 HasUsableTokenPlan 必为 false），已删除以免误导。

	return &GateError{
		Code:    402,
		Type:    "insufficient_user_quota",
		Message: "余额不足且没有可用额度包，请充值或购买额度包后再试（当前 " + FmtMoney(balance, 4) + " 元）",
	}
}

// GateError 余额门拒绝
type GateError struct {
	Code    int
	Type    string
	Message string
}

func floatOf(m map[string]any, key string) float64 {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case float64:
		return x
	case int64:
		return float64(x)
	case string:
		return parseFloatLoose(x)
	case []byte:
		return parseFloatLoose(string(x))
	}
	return 0
}

// floatOf / parseFloatLoose / maxInt / minInt / roundTo / formatFloatFixed
// 已拆到 numberutil.go（本文件只保留余额门相关的逻辑）。
