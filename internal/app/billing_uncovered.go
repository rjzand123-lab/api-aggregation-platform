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

import (
	"log"
	"math"

	"aiapigo/internal/app/usergrant"
)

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
	// 以下是**单列（合计池）路径**：三列全 0 的批次按合计口径扣。
	//
	// ## 2026-12-07 修：跨模型倍率原来在这条路上完全没生效
	//
	// 旧实现直接 n := TokenPlanTokens(tokens)，**不传 model**。而 24 个在售
	// 包改造后全是合计池（分项三列全 0），于是：
	//
	//	调 deepseek-flash（锚模型）→ 扣 N
	//	调 deepseek-v4-pro（贵 5 倍）→ 也扣 N
	//
	// 贵模型与锚模型扣同一个数，等于贵模型白送。分项模式下倍率是生效的
	// （consumeTokenPlanParts 会算 CrossModelMultiplier），只有合计池漏了。
	//
	// 修法：三项各自乘跨模型倍率后再折成计费 token。不能用「总量 × 某个
	// 平均倍率」——三项单价差 176 倍，取平均会让「全是输出」与「全是命中」
	// 扣成同一个数。
	n := planBilledTokens(tokens, a, sourceID, model)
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

// planBilledTokens 合计池口径下，一次调用应扣多少计费 token（含跨模型倍率）
//
// ## 为什么不能直接 TokenPlanTokens(tokens)
//
// TokenPlanTokens 只回答「这批用量按锚模型该扣多少」，它不知道这次用的是
// 哪个模型。合计池包的额度是按锚模型（deepseek-flash）标定的，用户调更贵的
// 模型时必须按比例多扣，否则贵模型等于免费。
//
// ## 为什么三项分别乘而不是总量乘一个平均倍率
//
// 三项单价差 176 倍（命中 0.0256 / 未命中 1.28 / 输出 5.12）。若取一个平均
// 倍率，会出现「全是输出」与「全是命中」扣成同一个数——而前者真实成本是
// 后者的 200 倍。必须逐项乘，再按 TokenPlanTokens 的同一套折算合成一个数：
//
//	计费 token = miss×mult.Miss + out×mult.Out + (hit×mult.Hit)/10
//
// 与 TokenPlanTokens 的唯一区别是三项各带了倍率；锚模型倍率恒 1/1/1，
// 所以锚模型的结果与原口径逐 token 相同（有测试盯着这条）。
//
// ## 倍率读不到时怎么办
//
// CrossModelMultiplier 在模型名为空/查不到价时返回 1/1/1，等价于原口径。
// 宁可按锚模型扣也不少扣：少扣是资损，多扣是客诉，前者不可逆。
func planBilledTokens(u Usage, a *App, sourceID int, model string) int64 {
	if u.Prompt <= 0 && u.Completion <= 0 && u.Cached <= 0 {
		return 0
	}
	cached := int64(u.Cached)
	if cached < 0 {
		cached = 0
	}
	uncached := int64(u.Prompt) - cached
	if uncached < 0 {
		uncached = 0
	}
	out := int64(u.Completion)
	if out < 0 {
		out = 0
	}
	// 模型名为空（价格算 0 的早退分支）时不必查价，直接走锚模型口径。
	if model == "" || a == nil {
		return TokenPlanTokens(u)
	}
	mult := usergrant.PartMultiplier{}
	mult.Hit, mult.Miss, mult.Out = CrossModelMultiplier(a, sourceID, model)
	mult = mult.Normalize()
	v := float64(uncached)*mult.Miss +
		float64(out)*mult.Out +
		float64(cached)*mult.Hit/tokenPlanCacheDivisor
	if v <= 0 {
		return 0
	}
	return int64(math.Round(v))
}