// 本文件由 logging.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

// sourceKeyCount 更新上游密钥计数
func (a *App) sourceKeyCount(keyID int, success bool, http int) {
	switch {
	case success:
		a.DB.Exec(`UPDATE source_keys SET success_count = success_count + 1,
			request_count = request_count + 1, consecutive_fail = 0, last_used = NOW() WHERE id = ?`, keyID)
	case http == 429:
		// 限流：只计请求数，不累计失败/降级
		a.DB.Exec("UPDATE source_keys SET request_count = request_count + 1, last_used = NOW() WHERE id = ?", keyID)
	case http == 502:
		// 2026-11-30：502 绝大多数是「客户端断开 / 流末尾取消」这类网络类失败，
		// 不代表密钥本身失效。若照常累加 consecutive_fail，攒满 3 次就会把
		// 一把好好的密钥标成「已降级」跳过——表现就是账号被自动换掉。
		// 这里只计 fail_count，不参与降级判定；密钥真失效会由 401/403 分支处理。
		a.DB.Exec("UPDATE source_keys SET fail_count = fail_count + 1, request_count = request_count + 1, last_used = NOW() WHERE id = ?", keyID)
	case http == 400 || http == 404 || http == 413 || http == 422 || (http >= 200 && http < 300):
		// 客户端/内容类错误：只计数不累计连续失败
		a.DB.Exec(`UPDATE source_keys SET fail_count = fail_count + 1,
			request_count = request_count + 1, last_used = NOW() WHERE id = ?`, keyID)
	default:
		a.DB.Exec(`UPDATE source_keys SET fail_count = fail_count + 1,
			request_count = request_count + 1, consecutive_fail = consecutive_fail + 1,
			last_used = NOW() WHERE id = ?`, keyID)
	}
}

// BillingCharge 上游成功后的扣费：算价 → 折扣 → 扣余额 → 累加密钥已用额度 → 回写日志
//
// model 是**源内真实模型名**（模块 F：别名只是对外展示名，计费按真名算，
// 否则「同一个真模型通过不同别名调用」会按两套价格计费，账目对不上）。
// fallbackModel 用于真名没有配费率时回落（通常传对外别名，例如别名
// deepseek-flash 已配全站费率、而新接入的上游真名还没来得及配价）。
//
// 「本次是否用到额外额度」由本函数**自行判定**（依据最终实际使用源的 tier
// 是否超出密钥所有者的等级范围），不由调用方传参：调用链上有主源/备源/
// 换模型重试多条路径，任何一处漏传都会让额度记账与折扣静默失效。
//
// stream 为 true 时本次扣费允许把余额扣到 -MaxNegativeBalanceYuan（流式透支，
// 见 stream_overdraft.go）。判定放在这里而不是由调用方直接改 billingApply：
// 扣费入口只有一个，透支口子必须与「这是一次流式调用」这个事实绑定，
// 任何新调用点漏传 stream 都只会退回钳 0 的安全行为，不会白开透支。
//
// 返回本次消费（元）。
func (a *App) BillingCharge(c *Client, sourceID, sourceKeyID int, model, fallbackModel string, tokens Usage, requestLogID int64, stream bool) float64 {
	userID := BillingUserID(c)
	if userID <= 0 {
		return 0
	}
	price := a.BillingPrice(sourceID, model)
	if price == nil && fallbackModel != "" && fallbackModel != model {
		// 真名无规则：回落别名规则（别名往往是用户视角的「同一个模型」，
		// 新建源漏配费率时不至于整单漏计费）
		price = a.BillingPrice(sourceID, fallbackModel)
	}
	cost := BillingCost(price, BillingTokens{
		Prompt: tokens.Prompt, Completion: tokens.Completion, Cached: tokens.Cached,
	})

	// 本次是否用到额外额度（超出原等级档位的调用）
	usedExtra := a.UsedExtraTier(c, sourceID)

	// 免费模型（2026-12-02）：目录里标了 is_free 的模型既不扣钱、
	// 也**不扣额度包**。必须在下面 cost<=0 的分支之前把 usedExtra 清掉，
	// 因为那个分支的语义是「价格算出来是 0 但模型不免费」——那种情况
	// 仍要照扣额度包，否则「把单价配成 0」就成了刷额度包的后门。
	//
	// 两者靠 freeModel 区分，而不是靠 cost 是否为 0：
	//   freeModel=true  → cost 是 0 因为模型免费 → 不扣额度包
	//   freeModel=false → cost 是 0 因为单价配成 0 → 照扣额度包
	// 两个名字都判：源内真实模型名（model）与对外模型名（fallbackModel）。
	// 目录以对外名为准，但计费链路两个都有，任一命中即按免费处理。
	freeModel := a.IsFreeModelAny(model, fallbackModel)

	// 价格系数：等级折扣（仅超额调用）+ 额外额度扣费模式，取最低值。
	//
	// 注意这里必须在 cost<=0 的早退**之前**算：即使本次价格算出来是 0
	// （如谷时价配成 0），也仍要记录 token 消耗，否则「免费模型调用」
	// 会绕过额度计量，用户拿额度去刷零价模型等于额度永不消耗。
	factor := a.GrantPriceFactor(c, usedExtra)

	// 跨档倍率（2026-11-27 新增）：用户调用高于自己等级的档位时加价。
	//
	// 与等级折扣**相乘**（需求明确）：最终价 = 原价 × 跨档倍率 × 等级折扣。
	// 两者是正交维度——折扣是「等级越高越便宜」的普适优惠，
	// 跨档倍率是「想用买不起的东西就多花钱」的越级加价。
	//
	// 档位取自**实际使用的源**而非请求里的模型名：同一模型名可能同时
	// 存在于多个档位的源上（family 模式），只有看实际源才知道这次
	// 究竟跨了几档。这与 UsedExtraTier 的判定口径一致。
	factor = combineCrossTierAndDiscount(factor, a.CrossTierFactorFor(c, sourceID))

	// 贡献者调用自己的上游账号（2026-11-27）：不扣额度包 token，
	// 只收平台服务费（平台当时价格 ×0.1）。
	//
	// 判定依据是**本次实际使用的上游密钥**归属，不是源归属：
	// 一个源下可能同时挂管理员主账号与用户贡献的账号，只有看
	// source_key_id 才知道这次究竟用了谁的账号。
	//
	// 为什么直接覆盖 factor 而不是相乘：需求是「只收那一点钱」，
	// 即最终价 = 平台价 × 0.1。若相乘会叠上等级折扣/跨档倍率，
	// 结果既不是 0.1 也不是原价，与需求不符。
	//
	// 注意 usedExtra 仍要按原逻辑记账：贡献者用自己账号不消耗额度包，
	// 但若他调的是**别人**的档位资源，该扣的还是要扣（见下方 GrantConsume）。
	ownKey := a.IsOwnContributedKey(userID, sourceKeyID)
	if ownKey {
		factor = PlatformFeeFactor
	}
	charged := roundTo(cost*factor, 6)

	// 免费模型：价格系数直接归零，且不消耗额度包。
	// 放在 factor 计算之后、charged 之前，是为了让上面的折扣/跨档倍率
	// 逻辑保持原样（免费模型不参与任何加价/打折的计算路径）。
	if freeModel {
		factor = 0
		charged = 0
		usedExtra = false
	}

	if cost <= 0 {
		// 价格算出来是 0：不写余额流水（0 元流水会让账目里充满无意义记录），
		// 但仍计 token 用量，保证额度不会被零价模型绕过。
		if usedExtra {
			a.GrantConsume(userID, int64(tokens.Prompt+tokens.Completion+tokens.Cached))
		}
		return 0
	}

	if charged <= 0 {
		// 系数为 0（不扣余额模式）：同上，只计用量不写流水。
		if usedExtra {
			a.GrantConsume(userID, int64(tokens.Prompt+tokens.Completion+tokens.Cached))
		}
		return 0
	}

	// allowNegative 只在流式路径放行：非流式请求没有「已发出但还没计费的内容」，
	// 扣成负数没有任何正当理由（见 billingApply 的函数注释）。
	a.billingApply(userID, -charged, "consume", "模型 "+model+" 调用消费", "system", billingMeta{
		KeyID:        c.KeyID,
		Model:        model,
		SourceID:     sourceID,
		Tokens:       tokens,
		RequestLogID: requestLogID,
	}, stream)

	// 累加密钥已用额度（按实收金额，不是原价：否则「半价」在封顶校验里
	// 仍按全价累计，用户会提前撞到 quota_limit）
	if c.KeyID > 0 {
		a.DB.Exec("UPDATE client_keys SET quota_used = quota_used + ? WHERE id = ?", charged, c.KeyID)
		// 立即失效该密钥的 auth 缓存：封顶检查读的是缓存里的 quota_used，
		// 不失效的话最多滞后一个 TTL（15s），会被并发请求打穿
		if kv := strOf(c.Key, "key_value"); kv != "" {
			a.l1.del("auth:" + kv)
			a.Redis.Del("auth:" + kv)
		}
	}

	// 额度消耗记账：按 token 总量（输入+输出+缓存命中）累加。
	//
	// 为什么用总量而不是「输入+输出」：缓存命中的 token 同样是上游实际
	// 处理的量，且本项目 usage_totals 的全站口径也是三者之和，保持一处口径
	// 才不会出现「用户看剩余额度还剩很多，后台按另一口径算已用尽」。
	if usedExtra {
		a.GrantConsume(userID, int64(tokens.Prompt+tokens.Completion+tokens.Cached))
	}
	return charged
}

// billingMeta 计费元信息
type billingMeta struct {
	KeyID        int
	Model        string
	SourceID     int
	Tokens       Usage
	RequestLogID int64
	GrantPart    float64
	ExpireDays   int
}
