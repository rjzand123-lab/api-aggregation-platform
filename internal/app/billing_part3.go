// 本文件由 billing.go 按职责拆分而来（原文件超 200 行硬上限）。
//
// 职责：**余额门**——请求发出前判断「这个人现在能不能发请求」。
// 通用数字工具（floatOf / roundTo 等）已拆到 numberutil.go。
package app

import "aiapigo/internal/app/usergrant"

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
	// ②.五 额度包被自动暂停：只有「这一笔确实要用包」时才拿它拒绝
	//
	// 判据从「未锁定档位」改为「通道不是余额」：锁定档位已经不再表示走余额，
	// 而抽到余额的人本来就不用包，按暂停拒绝等于把「我不花你的额度」也否掉。
	if channel != ChannelBalance && !a.HasUsableTokenPlan(*c.UserID) && a.HasPausedTokenPlan(*c.UserID) {
		return &GateError{
			Code: 403,
			Type: "grant_paused",
			Message: "检测到可能存在异常使用，已将额度包暂停。后续将由管理员进行审核。" +
				"由于管理员不会时时刻刻查看，请通过渠道联系管理员。",
		}
	}
	// 手动「只用额度包」：没有可用包就直接拒绝，且必须说清楚
	if channel == ChannelTokenPlan && c.BillingMode == BillingModePlan && !a.HasUsableTokenPlan(*c.UserID) {
		// 峰时 + 只有谷价版包：包还在、只是时段不对。拒绝理由必须
		// 说清楚，不能让他以为「包用完了」——那会诱发重复购买。
		//
		// HasUsableTokenPlan 已经把谷价包从可用集合里剔掉了（见
		// billingchannel.go 的 hasUsablePackageAt），所以走到这里是
		// 「没有时段可用的包」；再据「有没有有效谷价包」区分两种原因。
		if a.BillingIsPeak(nil) && a.hasValleyPackageActive(*c.UserID) {
			return &GateError{
				Code: 403,
				Type: "valley_peak_only",
				Message: "你的额度包是谷价版，只能在谷时使用（高峰时段：工作日 9:00–12:00、" +
					"14:00–18:00；周末与法定节假日全天为谷时）。请等到谷时再调用，" +
					"或在密钥设置里把计费方式切换为「自动」或「按量付费」。",
			}
		}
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

	// 「用完即停」开关（grant_exhaust_action）已不再参与判定（2026-12-08）。
	//
	// 自动模式的顺序链本身就表达了「先花谁」：用户把「按量付费」排在第几位，
	// 就是允许系统在什么时候花钱。再加一道「即使没钱也不许花」的开关，
	// 只会让两条规则互相打架（实测：选了按量付费却被「用完即停」拦死）。
	// 列保留在库里（兼容旧数据与后台查看），但不再读取。

	// ②.九 三段全付不起（没有包、余额也是 0）：直接拒绝
	//
	// 与 billing_enforce 无关：那是「允不允许欠费」的策略开关，而这里回答的是
	// 「这一笔到底有没有东西可付」。没有口袋可扣的单子如果放过去，成本全落在平台。
	if channel == ChannelBalance && BillingUserID(c) > 0 &&
		!a.HasUsableTokenPlan(*c.UserID) && floatOf(c.User, "balance") <= 0 {
		return &GateError{
			Code:    402,
			Type:    "insufficient_user_quota",
			Message: "余额不足且没有可用额度包，请充值或购买额度包后再试（当前 " + FmtMoney(floatOf(c.User, "balance"), 4) + " 元）",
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

// hasValleyPackageActive 该用户是否有**未过期**的谷价版批次（含已暂停）
//
// 只用于余额门区分「谷价包在峰时不可用」与「包真用完了」两种拒绝原因。
// 用未过滤 Active() 的原始批次：暂停的谷价包即使不参与扣减，也说明
// 「用户确实持有谷价包」，拒绝文案就该指向时段而不是「包已用完」。
func (a *App) hasValleyPackageActive(userID int) bool {
	if userID <= 0 {
		return false
	}
	now := a.Now()
	for _, g := range a.UserGrantSet(userID).Grants {
		if g == nil || !g.Enabled || g.Expired(now) {
			continue
		}
		if g.PeakMode() == usergrant.PeakNone {
			return true
		}
	}
	return false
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
