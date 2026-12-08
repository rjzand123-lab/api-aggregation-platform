// 额度消费（记录用量）与「是否用到额外档位」的判定。
//
// 2026-12-06 从 grantbridge.go 拆出：那边加入扣减结果返回后到 275 行
// （超 240 死线）。拆分依据是职责——grantbridge.go 管**读取与权限口径**
// （这个用户能用哪些档、还剩多少），本文件管**消费记账**（这次调用
// 该扣哪份包、扣了多少、没扣上的部分怎么办）。
//
// 两者最容易混的地方是「都不改配置」：本文件只动 token_used，
// 绝不碰 tier_mask / token_limit / expire_at。
package app

import (
	"aiapigo/internal/app/usergrant"
)

// GrantConsumeTier 按档位记录一次额度消耗（tier<0 = 不限档位）
//
// ## 为什么要带档位（2026-12-05）
//
// 「每天送的 1000 万只能用于初级模型」这条要求，靠的就是扣减时匹配档位：
// 日额度包 tier_mask=1，只覆盖 bit0，所以高级档调用扣不到它。
// 详见 usergrant/store_part2.go 的 AddUsedTier。
//
// ## 传错档位会怎样
//
// 传一个包没覆盖的档位 → 一次都不扣 → 等于白送额度。
// 传负数 → 退回旧的「不限档位」行为 → 日额度又会被高级调用吃掉。
// 所以计费链路必须传**实际使用源的档位**（TierEffective 归一后）。
func (a *App) GrantConsumeTier(userID int, tokens int64, tier int) {
	a.GrantConsumeTierResult(userID, tokens, tier)
}

// GrantConsumeTierResult 同 GrantConsumeTier，但把扣减结果交回调用方
//
// ## 为什么需要返回值（2026-12-06）
//
// 计费链路必须知道「这份用量到底有没有被包买单」。旧实现吞掉一切，
// 于是三种完全不同的结局在调用方看来一模一样：
//
//	扣满      → 正常
//	没匹配上  → 本次档位没有任何包覆盖，**包没扣、余额也没扣**
//	只扣一部分 → 包在半路用尽，剩下的量同样无人买单
//
// 后两种是真实的白送路径：请求已经成功返回，钱和量都没收到。
// 返回 ConsumeResult 让 BillingCharge 能把 Leftover 明确处理掉
// （按密钥开关转余额，或至少留下可搜到的告警日志）。
//
// 写库失败也不吞：返回 err 由调用方记录，绝不表现为「扣了但没落库」。
func (a *App) GrantConsumeTierResult(userID int, tokens int64, tier int) (usergrant.ConsumeResult, error) {
	return a.GrantConsumeTierOut(userID, tokens, tier, 0)
}

// GrantConsumeTierOut 同 GrantConsumeTierResult，但把本次输出量一并记账
//
// ## 为什么输出要一路传到这里（2026-12-07）
//
// 输出防护规则（输出占本份额度 0.6% 标可疑、1% 自动暂停）只有一个
// 数据来源：批次上的「已用输出」。合计池路径此前从不写这一列，
// 于是规则在占绝大多数的包上**完全不生效**——它只对存量的分项包有效。
//
// 量纲与 tokens 相同（已乘跨模型倍率的额度 token），见
// usergrant.ConsumeTierOut 的注释。
// ## 峰时标记（2026-12-08）
//
// peak 由本函数按**当前时刻**算（BillingIsPeak(nil)），不要求调用方传：
// 计费链路有七八处调用点，让每处都记得传峰时标记，漏一处就是「那个入口
// 的均衡版包不受峰时限制」——而这种漏法不会报错，只会让成本假设悄悄失效。
// 判定时刻与计价时刻用同一个 BillingIsPeak，两者不会分叉。
func (a *App) GrantConsumeTierOut(userID int, tokens int64, tier int, out int64) (usergrant.ConsumeResult, error) {
	var res usergrant.ConsumeResult
	if userID <= 0 || tokens <= 0 {
		return res, nil
	}
	// 只有确实存在批次时才写库，避免给没有额度的用户白跑一次事务
	if a.UserGrantSet(userID).Len() == 0 {
		res.Leftover = tokens
		return res, nil
	}
	return a.grantStore().ConsumeTierOutPeak(userID, tokens, tier, out, a.BillingIsPeak(nil))
}

// GrantResumeBatch 恢复一份被自动暂停的额度（管理员核实后调用）
//
// 三件事必须原子完成，见 usergrant.ResumeBatch：清暂停、清可疑、
// 把输出基线抬到当前已用输出。只清暂停不清基线，用户下一次调用立刻
// 再次越线，表现为「点了恢复一刷新又暂停了」。
func (a *App) GrantResumeBatch(userID, batchID int) error {
	if a == nil || userID <= 0 || batchID <= 0 {
		return nil
	}
	return a.grantStore().ResumeBatch(userID, batchID)
}

// UsedExtraTier 本次调用是否「用到了额外额度」
//
// 判定依据是**最终实际使用的源**的档位，而不是请求里写的模型名：
//
//	源 tier 落在 BaseTierMask（原等级）内        → 没用到额外额度
//	源 tier 超出 BaseTierMask 但在 TierMask 内   → 用到了额外额度
//
// 为什么必须看实际源：同一模型名可能同时存在于多个档位的源上（family 模式），
// 只看模型名无法判断这次到底花的是哪一档的配额。看实际源则精确到「这次
// 真的调了高级档的上游」，计价与记账才对得上。
//
// 反代档（tier=4）不参与档位折扣：它走的是另一套权限体系
// （密钥类型而非档位掩码），硬套档位会得出错误结论。
//
// **2026-11-26 修正**：不再按「反代协议」判反代，只看档位。
//
// **2026-12-03**：tier=4 已废弃（迁移改写成 3），下面这个分支只为兼容
// 「迁移尚未跑完」的窗口与旧版本回滚，新数据走不到。
// 反代协议渠道若把模型分类设成 0..3，它就是一个普通档位的源，
// 该不该扣额度要按它自己的档位算——否则「高级档额度 + 高级档反代渠道」
// 会被误判成反代额度消费（记账、折扣全错）。
func (a *App) UsedExtraTier(c *Client, sourceID int) bool {
	if c == nil || c.UserID == nil || *c.UserID <= 0 {
		return false
	}
	// 用户没有额外额度时，任何调用都不可能是「用额外额度」
	if c.ExtraTierMask == 0 {
		return false
	}
	if sourceID <= 0 {
		return false
	}
	src := a.SourceByID(sourceID)
	if src == nil {
		return false
	}
	if intOf(src, "tier") == TierRelay {
		// 反代档：本次是否「靠额度才被允许」
		//
		// **2026-11-27 口径变更**：反代渠道已等同最高档（见 tiers.go 的
		// TierEffective），权限由「最高档位掩码」（bit3）决定，不再依赖
		// key_type=6 或等级顶格。因此「是否消耗额度」也应按 bit3 判定，
		// 与普通最高档完全一致：
		//
		//	初级用户（base 无 bit3）+ 额度授予 bit3 → 本次消耗额度
		//	最高级用户（base 已含 bit3）           → 不消耗额度
		//
		// 旧实现用 `c.RelayAllowed && !c.RelayOwned`（反代权限体系），
		// 在「勾了最高就能调反代」之后会判错：初级用户靠密钥勾选（而非额度）
		// 调反代时 RelayOwned=false、RelayAllowed 也可能为 false，
		// 结果是「用了额度却不扣额度」→ 额度永远用不尽。
		return usergrant.GrantsExtraTier(c.BaseTierMask, c.ExtraOnlyTierMask()|c.BaseTierMask, 3)
	}
	tier := intOf(src, "tier")
	// 用「额度解锁位」而不是密钥声明的 TierMask 判定（2026-11-24 修）：
	//
	// 原实现传 c.TierMask（密钥 key_tiers 原值），当密钥勾的档位超出用户
	// 原等级时，即使额度已用尽（EffectiveTierMask 已裁掉该位），
	// 这里仍会因为 TierMask 含该位而误判「用到了额度」→ 继续扣额度、
	// 继续给折扣，形成「额度用完了还在花」的错误。
	// ExtraOnlyTierMask = EffectiveTierMask &^ BaseTierMask 已经含回落语义。
	return usergrant.GrantsExtraTier(c.BaseTierMask, c.ExtraOnlyTierMask()|c.BaseTierMask, tier)
}
