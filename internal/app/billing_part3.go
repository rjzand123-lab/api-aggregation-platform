// 本文件由 billing.go 按职责拆分而来（原文件超 200 行硬上限）。
//
// 职责：**余额门**——请求发出前判断「这个人现在能不能发请求」。
// 通用数字工具（floatOf / roundTo 等）已拆到 numberutil.go。
package app

// BillingGate 请求前余额门。返回 nil 放行，否则返回错误描述。
//
// 两道门**必须互相独立**（2026-11-29 修复）：
//
//	① 密钥级消费封顶 quota_limit —— 密钥自己的属性
//	② 用户余额不足拦截        —— 由 billing_enforce 开关控制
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
	// ② 用户余额不足拦截：开关关闭或超级密钥（未绑定用户）时放行
	if !a.BillingEnforced() || BillingUserID(c) <= 0 {
		return nil
	}
	balance := floatOf(c.User, "balance")
	if balance > 0 {
		return nil
	}

	// ③ **2026-12-04 双通道体系**：余额为 0 但还有可用 Token Plan 时放行。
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
	// ## 免费用户的每日额度也是「包」
	//
	// 免费用户每天自动获得一份当日有效的免费 Token Plan（见
	// freedaily.go 的实现说明）。所以这条分支同时覆盖了免费用户，
	// 不需要为「免费用户」再写一条特判。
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
