// 未被额度包覆盖的用量如何结清（2026-12-06）。
//
// ## 这个文件解决什么
//
// Token Plan 通道的前提是「这次调用的档位有包覆盖」。但用户能调到某个
// 档位，未必有包覆盖它：
//
//	密钥勾了最高档（权限来自勾选/等级/月卡） + 只有一份初级档日额度
//	→ 余额门看到「有可用包」放行
//	→ 扣包时按档位过滤，一份都匹配不上
//	→ 旧实现直接丢弃剩余量：**请求成功、包没扣、余额也没扣**
//
// 同理还有「包在半路用尽」：扣了前一半，后一半没有归属。
//
// ## 为什么不能一律扣余额
//
// 方案 A 的核心是「额度包用完就停，即便充了钱也不行，必须显式打开
// 继续扣余额的开关」。用户没打开开关时，系统偷偷扣钱比不扣更糟——
// 那是把「用完即停」变成了「悄悄收费」，属于客诉级问题。
//
// 所以这里按密钥开关分流，两种结局都必须留下可检索的痕迹：
//
//	!GrantExhaustStop（用户显式选择继续扣余额）→ 按比例转余额
//	 GrantExhaustStop（用完即停）              → 不扣钱，写告警日志
package app

import "log"

// settleUncoveredTokens 处理 Token Plan 通道里没有被任何包覆盖的用量
//
// 参数全部来自 BillingCharge，语义保持一致：
//
//	leftover  没被包覆盖的计费 token 数
//	total     本次计费 token 总数（算比例用，必须 > 0）
//	charged   本次按原价 × 系数算出的应收金额（转余额时按比例取）
func (a *App) settleUncoveredTokens(c *Client, userID int, leftover, total int64, charged float64,
	model string, sourceID int, tokens Usage, requestLogID int64, stream bool) {
	if leftover <= 0 || total <= 0 || userID <= 0 {
		return
	}
	ratio := float64(leftover) / float64(total)
	if ratio > 1 {
		ratio = 1
	}

	// 用完即停：不扣钱，但必须让人看得见。
	//
	// 只告警不拦截：请求已经成功返回了，此时拒绝等于让用户白等一次。
	// 真正的拦截在下一次请求的余额门（BillingGate）——那里应当按
	// 本次实际档位判断，见 GateTierHint。
	if c == nil || c.GrantExhaustStop {
		log.Printf("[billing] 额度包未覆盖本次调用（用完即停，未扣余额）user=%d key=%d model=%s "+
			"tier_source=%d 未覆盖=%d/%d（%.1f%%）金额≈%.6f",
			userID, keyIDOf(c), model, sourceID, leftover, total, ratio*100, charged*ratio)
		return
	}

	// 显式允许继续扣余额：把未覆盖的那一部分转成余额消费。
	part := roundTo(charged*ratio, 6)
	if part <= 0 {
		return
	}
	a.billingApply(userID, -part, "consume", "模型 "+model+" 超额用量（额度包未覆盖部分）", "system", billingMeta{
		KeyID:        keyIDOf(c),
		Model:        model,
		SourceID:     sourceID,
		Tokens:       tokens,
		RequestLogID: requestLogID,
	}, stream)
	log.Printf("[billing] 额度包未覆盖部分已转余额 user=%d key=%d model=%s 未覆盖=%d/%d 金额=%.6f",
		userID, keyIDOf(c), model, leftover, total, part)
}

// keyIDOf 取密钥 ID（c 可能为 nil）
func keyIDOf(c *Client) int {
	if c == nil {
		return 0
	}
	return c.KeyID
}

// consumeTokenPlan 记一次 Token Plan 用量（含未覆盖部分的结算）
//
// ## 为什么抽成一个函数（2026-12-06）
//
// 需要记额度用量的入口有两个：正常分流后的 Token Plan 分支，以及
// 「价格算出来是 0」的早退分支。两处若各写一遍，必然漂移——旧实现
// 正是这样：主链路传档位 + 折算，早退分支传 -1 + 原始求和，
// 同一份用量记出两种数，且早退分支还额外要求 usedExtra。
//
// 参数 charged 只在「未覆盖部分转余额」时用到；早退分支传 0
// （金额本来就是 0，没有可转的部分）。
func (a *App) consumeTokenPlan(c *Client, userID int, tokens Usage, sourceID int,
	charged float64, model string, requestLogID int64, stream bool) {
	// **必须传实际源的档位**：日额度包只开 bit0，传档位后它只会被初级档
	// 调用消耗。用 TierEffective 归一（历史值 tier=4 折成 3），与权限判定同源。
	// 源查不到时传 -1（不限档位）而不是 0：传 0 会让「查不到源」的调用
	// 去扣日额度，比不扣更糟。
	tier := -1
	if src := a.SourceByID(sourceID); src != nil {
		tier = TierEffective(intOf(src, "tier"))
	}
	// 分项模式与单列模式的分流判据必须来自**同一次**额度集合读取：
	// GetSet 在缓存未命中时会落到 DB，为了分流再读一次等于热路径上多一次
	// 查询，且两次读之间包可能刚被扣满，会出现「按分项判定、按单列扣减」。
	set := a.UserGrantSet(userID)
	if a.planHasPartBatch(set) {
		// 分项包：三项各自乘跨模型倍率后独立扣减（见 planmultiplier_parts.go）
		a.consumeTokenPlanParts(c, userID, tokens, sourceID, charged, model, requestLogID, stream, tier)
		return
	}
	// 以下是**单列历史包**的原路径，一行未改：三列全 0 的批次必须继续按
	// 旧口径扣，否则存量订单的额度会突然按分项重新折算而失真。
	n := TokenPlanTokens(tokens)
	if n <= 0 {
		return
	}
	consume, err := a.GrantConsumeTierResult(userID, n, tier)
	if err != nil {
		log.Printf("[billing] 额度扣减失败 user=%d tier=%d tokens=%d: %v（本次未记入包）",
			userID, tier, n, err)
	}
	// 未覆盖部分必须明确处理，绝不静默丢弃（见 billing_uncovered.go）
	if consume.Leftover > 0 {
		a.settleUncoveredTokens(c, userID, consume.Leftover, n, charged, model, sourceID, tokens, requestLogID, stream)
	}
}
