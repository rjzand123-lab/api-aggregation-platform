// 分项额度扣减的计费侧入口（2026-12-06）。
//
// ## 为什么单独成文件
//
// billing_uncovered.go 已经承担「未覆盖用量如何结清」的说明与实现，
// 再塞进分项拆分 + 倍率 + 扣减会把它推到 240 行死线以上。按职责拆：
// 那个文件回答「走单列还是分项、没扣上的怎么办」，本文件回答
// 「分项这一次到底扣多少」。
//
// ## 三项的单位必须一致
//
// ConsumeParts 返回的 Deducted / Leftover 是**额度单位**（已乘倍率后的
// 扣减量），所以本文件算的 total 也必须用同一口径，否则
// settleUncoveredTokens 里的 ratio = leftover/total 会失真 ——
// 那是「按比例把未覆盖部分转余额」的唯一依据，比例错了就是金额错。
package app

import (
	"aiapigo/internal/app/usergrant"
)

// planPartUsage 把一次调用的原始用量拆成三项（折算**前**的真实量）
//
// 与 TokenPlanTokens / BillingCost 同源：Prompt 已包含 Cached，所以
// 未命中 = Prompt - Cached，不能拿 Prompt 当未命中再去加 Cached。
//
// 三处钳负都是必要的：上游改字段口径时会出现 Cached > Prompt、或负 token，
// 不钳会算出负的未命中量，把额度「倒赚」回去。
func planPartUsage(u Usage) usergrant.PartUsage {
	prompt := int64(u.Prompt)
	if prompt < 0 {
		prompt = 0
	}
	cached := int64(u.Cached)
	if cached < 0 {
		cached = 0
	}
	if cached > prompt {
		// 脏数据：命中量不可能超过输入总量，按全命中处理（未命中归零）
		cached = prompt
	}
	out := int64(u.Completion)
	if out < 0 {
		out = 0
	}
	return usergrant.PartUsage{Hit: cached, Miss: prompt - cached, Out: out}
}

// planHasPartBatch 该用户手上是否有「分项模式」的额度包
//
// ## 为什么不能用 token_limit 判断
//
// 分项包落库时 token_limit 仍写「三项之和」作为等价总量（那 20+ 处只读
// TokenLimit 的调用点靠它继续工作）。于是单列历史包与分项包的 token_limit
// **都大于 0**，用它区分必然全部判成分项，历史包会被按分项扣。
//
// 唯一可靠的判据是三项额度列之和 > 0：迁移给历史行的默认值就是 0，所以
// 「三项全 0」精确等价于「这是改造前的单列包」。
//
// ## 为什么要 Active() 而不是全部批次
//
// 已过期/已用尽/已停用的批次不参与任何扣减（扣减侧同样先 Active 再过滤），
// 拿它们判定会让「分项包刚用完、手上只剩单列包」的用户继续走分项路径。
//
// ## 混合场景
//
// 用户同时持有单列历史包与分项包时判为分项模式：ConsumeParts 内部对
// 「三项全 0 的批次」回落旧单列口径，两种包能在同一次扣减里各自按自己的
// 口径记账。这里不做拆分，避免两处各实现一遍兼容逻辑。
func (a *App) planHasPartBatch(gs *usergrant.GrantSet) bool {
	for _, g := range gs.Active(a.Now()) {
		if g == nil {
			continue
		}
		if g.TokenLimitHit+g.TokenLimitMiss+g.TokenLimitOut > 0 {
			return true
		}
	}
	return false
}

// planPartUnits 折算后的「额度单位」总量（**金额加权**的等价总量）
//
// ## 为什么是金额加权而不是 token 个数求和（2026-12-06 修）
//
// 这个数唯一的用途是当 ratio 的分母：`ratio = leftover / total`，然后
// `金额 = charged × ratio`（见 settleUncoveredTokens）。charged 是元，
// 所以 ratio 必须是「未覆盖部分占总**金额**的比例」。
//
// 若按 token 个数求和，等于把最贵的输出按最便宜的命中权重去切钱。
// 实测画像（命中 96.4% / 输出 0.5%）下，只有输出未覆盖时：
//
//	按 token 个数：50万 / 1亿        = 0.50%
//	按金额加权：  4.40 元 / 18.32 元 = 24.02%
//
// 差 48 倍 —— 用前者会少收 97.9% 的应收款，而且不报错。
//
// EquivalentTokens 正是「三项各自乘单价后求和 ÷ 基准价」，天然金额加权，
// 且与 ConsumeParts 内部的 Deducted 用的是同一个函数，两处不可能漂移。
// u.Scaled(m) 也与 ConsumeParts 内部同源（逐项 round + 钳负 + 零倍率兜 1）。
func planPartUnits(u usergrant.PartUsage, m usergrant.PartMultiplier) int64 {
	return usergrant.EquivalentTokens(u.Scaled(m))
}

// grantConsumePartsResult 分项扣减的桥接（供计费链路调用）
//
// 与 GrantConsumeTierResult 同构：先看有没有批次，没有就整份算未覆盖，
// 避免给没有额度的用户白跑一次事务（事务里有 SELECT ... FOR UPDATE）。
// ## singleNeed 为什么必须单独传（2026-12-06）
//
// 历史包（三项全 0）的 token_limit 是按**旧口径**标定的：
// 「未命中 + 输出 + 缓存/10」，与分项包的金额加权等价总量**不是同一量纲**。
// 实测画像下两者差 3.37 倍，用错会让存量用户额度掉快 3 倍多。
//
// 所以历史包的扣减量必须由 app 层用 TokenPlanTokens 算好传进去
// （usergrant 不能 import app，否则循环依赖）。usergrant 只负责
// 「这个数怎么分配到历史包」，不重复实现旧口径 —— 重复实现必然漂移。
func (a *App) grantConsumePartsResult(userID int, u usergrant.PartUsage,
	m usergrant.PartMultiplier, singleNeed int64, tier int) (usergrant.ConsumeResult, error) {
	var res usergrant.ConsumeResult
	total := planPartUnits(u, m)
	if userID <= 0 || total <= 0 {
		return res, nil
	}
	if a.UserGrantSet(userID).Len() == 0 {
		res.Leftover = total
		return res, nil
	}
	return a.grantStore().ConsumeParts(userID, u, m, singleNeed, tier)
}

// consumeTokenPlanParts 分项模式下一次调用的扣减（含未覆盖部分结算）
//
// 与单列路径的区别只有两处：用量拆成三项、倍率从 price_rules 现算。
// 未覆盖部分的处理完全复用 settleUncoveredTokens —— 两条路径的结局必须
// 一致（用完即停就告警，开了开关就转余额），否则用户换个包就换了规则。
//
// ## 2026-12-07：扣减失败不再静默（审查 #3）
//
// 旧实现失败时只 log.Printf，而 ConsumeParts 失败返回的 Leftover 是零值 0，
// 于是下面的 if consume.Leftover > 0 恒不成立 —— 包没扣、余额也没扣，
// 一次数据库抖动就免单一次。现在：有限重试 → 仍失败则落补偿记录，
// 并把这笔用量**整份**当成未覆盖交给余额通道（宁可多收可退，不可静默免单），
// 同时把 error 上抛给调用方。
//
// 本路径的分母 total 与分子（ConsumeParts 返回的 Leftover）本来就同为
// 金额加权量纲（见 usergrant/store_consume_parts.go 的推导），无需换算。
func (a *App) consumeTokenPlanParts(c *Client, userID int, tokens Usage, sourceID int,
	charged float64, model string, requestLogID int64, stream bool, tier int) error {
	raw := planPartUsage(tokens)
	// 锚模型由 CrossModelMultiplier 特判成 1/1/1（不做除法），
	// 这里传的就是真实的 PartMultiplier，不要自己拼 1/1/1 ——
	// 否则非锚模型会被按 1:1 扣，等于白送额度。
	mult := usergrant.PartMultiplier{}
	mult.Hit, mult.Miss, mult.Out = CrossModelMultiplier(a, sourceID, model)

	// 两个量都要算，不能互相替代（2026-12-06）：
	//
	//	total      金额加权等价总量 → 当 ratio 分母，切金额用
	//	singleNeed 旧口径计费 token → 只喂历史包，否则存量用户额度掉快 3.37 倍
	total := planPartUnits(raw, mult)
	if total <= 0 {
		return nil
	}
	singleNeed := TokenPlanTokens(tokens)
	consume, attempts, err := consumeWithRetry(func() (usergrant.ConsumeResult, error) {
		return a.grantConsumePartsResult(userID, raw, mult, singleNeed, tier)
	})
	if err != nil {
		a.noteConsumeFail(c, userID, tier, total, charged, model, sourceID, requestLogID,
			"parts", attempts, err)
		consume = usergrant.ConsumeResult{Leftover: total}
	} else if consume.PolicyDivergence {
		// 「切换用尽口径能多放行多少」的证据计数（见 partexhaust_count.go）。
		//
		// 只在扣减成功后记：失败时批次状态没变，这次调用不构成任何口径分歧
		// 的样本（记进去会把「扣减失败」算成「本来会被停掉」，虚高）。
		// 纯内存原子加，热路径零查库。
		a.notePartExhaustDivergence(1)
	}
	if consume.Leftover > 0 {
		a.settleUncoveredTokens(c, userID, consume.Leftover, total, charged,
			model, sourceID, tokens, requestLogID, stream)
	}
	return err
}
