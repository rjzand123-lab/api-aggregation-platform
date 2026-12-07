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
//
// ## 量纲算术不在这里
//
// planBilledTokens / planUnits / uncoveredUnits 已按职责移到 billing_unit.go：
// 本文件只管「怎么结清」，折算与单位换算属于另一件事（也是审查 #4 的形态
// 最容易混进来的地方）。
package app

import (
	"log"

	"aiapigo/internal/app/usergrant"
)

// settleUncoveredTokens 处理 Token Plan 通道里没有被任何包覆盖的用量
//
// 参数语义（leftover 与 total **必须同量纲**，见 billing_unit.go）：
//
//	leftover  没被包覆盖的量（金额加权量纲）
//	total     本次合计用量（同一量纲，必须 > 0）
//	charged   本次按原价 × 系数算出的应收金额（转余额时按比例取）
//
// 2026-12-07：转余额失败不再静默。billingApply 现在会因「余额不足」返回
// insufficientBalanceError（并发下真的扣不动了），这里把它打出来——用户已经
// 拿到响应，我们只能保证「没收到的钱」在日志里看得见。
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
	if err := a.billingApply(userID, -part, "consume", "模型 "+model+" 超额用量（额度包未覆盖部分）", "system", billingMeta{
		KeyID:        keyIDOf(c),
		Model:        model,
		SourceID:     sourceID,
		Tokens:       tokens,
		RequestLogID: requestLogID,
	}, stream); err != nil {
		// 余额不足 / 库写失败：钱没收到，必须留痕（响应已经发出，无法再拒绝）
		log.Printf("[billing] 未覆盖部分转余额失败 user=%d model=%s 应收=%.6f: %v", userID, model, part, err)
		return
	}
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
//
// ## 2026-12-07 的两处修改
//
//	① 扣包失败：重试 + 补偿记录 + 把用量整份转交余额通道（审查 #3）
//	② 比例的分母换成金额加权等价总量，与分子同量纲（审查 #4）
//
// ## 为什么返回 error
//
// 旧实现在扣包失败时只打一行日志就 return，调用方（BillingCharge）完全
// 不知道这次没收到钱。现在把 error 上抛，调用方可以据此告警/统计；
// 现有调用点忽略返回值也不影响行为（Go 允许丢弃返回值），因此这次改动
// 不会牵动 logging_part3.go 的两处调用。
func (a *App) consumeTokenPlan(c *Client, userID int, tokens Usage, sourceID int,
	charged float64, model string, requestLogID int64, stream bool) error {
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
		return a.consumeTokenPlanParts(c, userID, tokens, sourceID, charged, model, requestLogID, stream, tier)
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
	//
	// planUnits 同时给出金额加权量纲的总量（切金额时的分母），两者用**同一个**
	// 倍率、同一次价格查询算出，见 billing_unit.go。
	//
	// 第三个返回值是本次输出折成的额度 token：它要一路传进扣减事务，
	// 否则「输出占本份额度」这个防护判据的分母来源永远是 0
	// （见 usergrant/grant_pause.go）。
	billed, money, billedOut := planUnitsOut(tokens, a, sourceID, model)
	if billed <= 0 {
		return nil
	}
	consume, attempts, err := consumeWithRetry(func() (usergrant.ConsumeResult, error) {
		return a.GrantConsumeTierOut(userID, billed, tier, billedOut)
	})
	if err != nil {
		// 补偿：日志 + 补偿记录（billing_fail_records）+ 整份用量视为未覆盖，
		// 交给下面的余额通道。宁可多收一笔可退，不可静默免单。
		a.noteConsumeFail(c, userID, tier, billed, charged, model, sourceID, requestLogID,
			"single", attempts, err)
		consume = usergrant.ConsumeResult{Leftover: billed}
	}
	// 输出防护：本次扣减是否把某份包推过了可疑线/暂停线。
	// 必须在扣减之后立刻调用（那时 res 里带着「本次刚发生」的批次 id），
	// 挪到上层就只剩「当前状态」，无法区分是不是这次造成的。
	a.noteOutputGuard(c, userID, consume, model, requestLogID, tokens)
	// 未覆盖部分必须明确处理，绝不静默丢弃（见本文件头）
	if consume.Leftover > 0 {
		total, left := money, consume.Leftover
		if money > 0 {
			// 分子（计费 token 量纲）换算到与分母同一量纲，见 billing_unit.go 的推导
			left = uncoveredUnits(consume.Leftover, billed, money)
		} else {
			total = billed
		}
		if total > 0 {
			a.settleUncoveredTokens(c, userID, left, total, charged, model, sourceID, tokens, requestLogID, stream)
		}
	}
	return err
}
