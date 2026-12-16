// 本文件由 logging.go 按职责拆分而来（原文件超 200 行硬上限）。
// 豁免：205 行（200 目标线之上，240 死线之下）。原因：本文件只有 BillingCharge 一个 183 行函数，内部依次是算价→折扣→扣余额→累加密钥已用额度→回写日志；它是计费唯一入口，按步骤拆出去会让「扣费只此一处」这条约束失效。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
package app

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
	//
	// 2026-12-16：跨档加价**已被按档位折扣取代**（见 paygtier_discount.go）。
	// 两者都表达「调更好的档位要多付」，叠加就变成重复收钱，且会把最高档
	// 从官方八折抬到 99.2%，直接破掉「比官方便宜」这条承诺。故只保留档位折扣。
	factor *= a.paygTierFactorFor(sourceID)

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

	// 先把「这次按原价值多少钱」写进 request_logs。
	//
	// **必须在所有 return 之前做**（2026-12-05 修）：cost 列原先没有任何
	// 写入点，生产库 3541 条日志 SUM(cost)=0 而余额流水有 -327 元，
	// 导致按档位/按模型的成本统计全部归零，定价无从依据。
	//
	// 写的是 cost（原价）而不是 charged（实收）：cost 的语义是
	// 「这次调用值多少钱」，用于成本追溯；实收金额在 balance_logs 里。
	// 两条通道都要写——Token Plan 通道不扣余额，但照样消耗了上游成本。
	a.writeRequestLogCost(requestLogID, cost)

	// 零价/零系数早退：仍然要计额度用量。
	//
	// **2026-12-06 修**：旧实现有三处偏差，合起来就是「零价模型刷额度」：
	//  ① 只在 usedExtra 时才扣包 —— 基础档调用（usedExtra=false）一个 token
	//     都不记，用户可以拿额度去跑零价模型而额度永不消耗；
	//  ② 用 GrantConsume（tier=-1）—— 关掉了档位过滤，日额度会被高级档吃掉；
	//  ③ 直接累加 Prompt+Completion+Cached —— 与主链路的 TokenPlanTokens
	//     （缓存按 1/10 折算）口径不同，同一份用量记出两种数。
	//
	// 现在与主链路完全同源：同一折算函数、同一档位、同一扣减入口。
	// 免费模型（freeModel）已在上面把用量视为 0 意义，这里单独排除。
	if cost <= 0 || charged <= 0 {
		if !freeModel {
			a.consumeTokenPlan(c, userID, tokens, sourceID, 0, model, 0, stream)
		}
		return 0
	}

	// ===== 2026-12-04 双通道分流 =====
	//
	// 到这里 charged 已算出（含折扣与倍率），但「走哪条通道」还没决定。
	// 两条通道互斥：
	//
	//	余额通道     → 照旧扣 users.balance（下面的 billingApply）
	//	Token Plan   → 扣额度包 token，**不扣余额**，charged 归零
	//
	// 为什么在 charged 算完之后才分流、而不是提前短路：价格仍然要算，
	// 因为 request_logs 要记录「这次按原价值多少钱」（成本可追溯），
	// 而且密钥的 quota_limit 封顶也要按金额累计。只是「从哪个口袋出」不同。
	channel := a.PickBillingChannel(c)
	if channel == ChannelTokenPlan {
		// Token Plan 通道：不动余额，只消耗包内 token。
		//
		// 注意这里**不再调用 billingApply**：那会写一条余额流水，
		// 用户会在钱包页看到「余额没变但有一条消费记录」，非常困惑。
		// 包的量由 GrantConsumeTier 记在 user_extra_grant_batches.token_used 上。
		//
		// **必须传实际源的档位**（2026-12-05）：日额度包只开 bit0，
		// 传档位后它只会被初级档调用消耗，不会被高级模型吃掉。
		// 用 TierEffective 归一：历史值 tier=4（反代）折成 3，与权限判定同源。
		// 源查不到时传 -1（不限档位）而不是 0：传 0 会让「查不到源」的
		// 调用去扣日额度，比不扣更糟。
		a.consumeTokenPlan(c, userID, tokens, sourceID, charged, model, requestLogID, stream)
		// 密钥封顶仍要累计：封顶是「这把密钥一共花了多少钱」的闸门，
		// 与从哪个口袋出无关（否则用户可以靠买包绕开封顶）。
		if c.KeyID > 0 {
			a.DB.Exec("UPDATE client_keys SET quota_used = quota_used + ? WHERE id = ?", charged, c.KeyID)
			if kv := strOf(c.Key, "key_value"); kv != "" {
				a.l1.del("auth:" + kv)
				a.Redis.Del("auth:" + kv)
			}
		}
		return charged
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

	// **2026-12-04 移除**：这里原有一段「usedExtra 时 GrantConsume」。
	//
	// 旧语义下额度包是「折扣券」，所以走余额扣费的同时还要记一笔额度消耗。
	// 双通道体系下两者互斥（见 billingchannel.go）：走余额通道就**不动额度包**。
	// 若保留这段，用户会看到「余额扣了钱，包的量也少了」——正是我们要消灭的
	// 那种「算不清自己花了什么」。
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
