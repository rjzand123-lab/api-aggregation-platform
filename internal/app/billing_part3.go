// 本文件由 billing.go 按职责拆分而来（原文件超 200 行硬上限）。
//
// 职责：**余额门**——请求发出前判断「这个人现在能不能发请求」。
// 通用数字工具（floatOf / roundTo 等）已拆到 numberutil.go。
package app

// BillingGate 请求前余额门。返回 nil 放行，否则返回错误描述。
//
// 四道判定**必须互相独立**（2026-11-29 修复，2026-12-05 扩为四道）：
//
//	① 密钥级消费封顶 quota_limit —— 密钥自己的属性
//	② 免费用户日额度硬门       —— 不受 billing_enforce 影响，**余额再多也不放行**
//	③ 用户余额不足拦截        —— 由 billing_enforce 开关控制
//	④ 余额 0 但有可用 Token Plan —— 放行（付费用户的包通道）
//
// ② 必须排在 ③ 之前：免费用户的日额度是「平台每天送的福利」，
// 不是「余额为 0 才生效的兜底」。排在后面的话，充值就成了绕过日上限的
// 后门（见函数内 ② 的详细说明）。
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
	// ② 免费用户日额度硬门（2026-12-05）：**余额再多也不放行**。
	//
	// ## 需求原话
	//
	// 「每天送的 1000 万免费额度，只能用于调用免费模型（初级模型）。
	// 用完了就直接用不了了，即便他充了钱也用不了 —— 每天必须锁死 1000 万。」
	//
	// ## 为什么必须排在余额判定之前
	//
	// 免费用户的 1000 万是「平台每天送的福利」，不是「余额为 0 才生效的
	// 兜底」。若放在余额判定之后，用户充 10 元就绕过了日额度上限，
	// 福利变成「先花完免费量、再花自己的钱」，与需求相反。
	//
	// 所以这里刻意**不看 balance**：免费用户的判定依据只有一个 ——
	// 今天那份日额度包还有没有余量。
	//
	// ## 为什么「有可用包就放行」对免费用户是错的
	//
	// 免费用户手里可能还有**付费包**（买的额度包/月卡）。那种情况下
	// 他花的不是日额度，而是自己买的量，不该被日额度锁死 —— 这就是
	// 「优先走额度包」的口径（见 billingchannel.go）。
	// 而日额度本身也是一份包，用尽后 Active() 就不再返回它，
	// 于是 HasUsableTokenPlan 自然变 false，门自动关上。
	//
	// 换句话说：**日额度用尽 = 没有可用包 = 拒绝**，不需要单独判断
	// 「今天用了多少」，复用额度包机制即可（见 freedaily.go）。
	//
	// ## 免费用户被扣成负余额的历史缺陷
	//
	// 2026-12-05 之前免费用户能靠 tier_locked 走余额通道（余额门放行 →
	// 通道选余额 → 实扣钱），user 22 被扣 1.395 元到 -0.084。
	// 本门与 billingchannel.go 的免费用户短路是同一个口径的两道闸。
	if a.IsFreeUser(c) {
		if a.HasUsableTokenPlan(*c.UserID) {
			return nil
		}
		return &GateError{
			Code: 402,
			Type: "free_daily_exhausted",
			Message: "今日免费额度已用完（每日 " + FmtMoney(float64(FreeDailyTokens)/1e6, 0) +
				" 百万 token），明天 0 点重置。购买额度包或升级为付费用户可继续使用",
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

	// ④ **2026-12-04 双通道体系**：余额为 0 但还有可用 Token Plan 时放行。
	//
	// ## 为什么这条必须存在
	//
	// 旧体系里额度包**不抵钱**（见 logging_part3.go：算完 charged 照样从
	// 余额扣，额度包只在跨档时消耗 token 并给折扣）。于是出现过这样的
	// 荒谬组合：用户花 29 元买了「1 亿 token 的月卡」，余额为 0，
	// 发第一个请求就被这道门拒了 —— 他买的额度一次都用不了。
	//
	// 现在额度包（Token Plan）是**独立的一条通道**：扣 token，不动余额。
	// 所以「余额 0」不再等于「不能发请求」，还要问一句「他有没有包」。
	//
	// ## 为什么判定用「有任一有效包」而不是「包内档位够」
	//
	// 档位是否够是**选源阶段**的事（auth_part2.go 的 EffectiveTierMask）。
	// 这里若再判一次档位，就要把选源逻辑复制一份，两处迟早漂移。
	// 本门只回答一个问题：**这个人现在能不能发请求**。
	// 答：余额有钱，或者手上有没用完的包。至于这次要调的模型他的包
	// 够不够，由权限链在选源时决定（够就调，不够就 404/model_not_allowed）。
	//
	// ## 免费用户已由 ② 提前处理
	//
	// 免费用户每天自动获得一份当日有效的免费 Token Plan（见 freedaily.go），
	// 他们根本走不到这里：② 已经用同一个 HasUsableTokenPlan 判定并返回。
	// 本条只服务付费用户（余额 0 但手里有包）。
	if a.HasUsableTokenPlan(*c.UserID) {
		return nil
	}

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
