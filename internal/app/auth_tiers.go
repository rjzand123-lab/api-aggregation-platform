// Client 的档位派生：运行时掩码里「哪些位不是密钥勾选的」。
//
// 从 auth.go 拆出（原文件超 200 行硬上限）。
//
// 这两个方法回答的是同一件事的两面：
//
//	ExtraOnlyTierMask → 哪几档是**资源包**带来的（选源优先 + 计费扣额度）
//	HasExclusive      → 该密钥是否带**专享**（可调自己贡献的上游账号）
//
// 它们都必须与 buildClient 的掩码公式严格对应（见 auth_part2.go）：
// 公式一改，这里的差集基准必须同步，否则会静默扣错钱。
package app

// ExtraOnlyTierMask 「仅因额外额度才解锁」的档位掩码
//
// 语义：本次真正可用的档位里，**靠资源包才拿到**的位。即
//
//	EffectiveTierMask &^ TierMask      （仅未锁定时非 0）
//
// 用途有两个，缺一不可：
//   - 「额度优先选源」排序（SourceCandidatesSort 的 extraMask）
//   - 计费时判定「本次是否消耗额度包」（UsedExtraTier → GrantConsume）
//
// **2026-11-27 口径修正（重要，改错会真扣钱）**：
//
// 旧实现是 `EffectiveTierMask &^ BaseTierMask`（对等级掩码取差），因为旧口径下
// 等级会授予档位。新口径下等级不再授予档位，若仍对 BaseTierMask 取差：
//
//	最高等级用户（base=15）自己勾了「最高」→ Effective=8, base=15
//	→ 8 &^ 15 = 0 …… 看起来对
//	但初级用户勾了「最高」→ Effective=8, base=1 → 8&^1=8 → 误判成消耗额度包
//	而实际上他一个资源包都没有（ExtraTierMask=0）
//
// 所以必须改成对 **TierMask**（勾选）取差：只有「额度包真正放开了勾选之外
// 的档位」才算消耗额度包。锁定状态下 Effective==TierMask，结果恒为 0 = 不动额度包，
// 与「锁定 = 先不用资源包」的语义完全一致。
//
// 反代位（bit4=16）的兼容映射**已删除**：bit4 现在是「专享档」，不再是反代。
// 反代渠道早已等同最高档（tiers.go 的 TierEffective），由 bit3 放行。
func (c *Client) ExtraOnlyTierMask() int {
	if c == nil {
		return 0
	}
	// 基准是「密钥勾选」。有两处补位**不是**额度包带来的，必须从差集里排掉：
	//
	//   bit4 专享   —— 贡献者身份派生（见 buildClient）
	//   bit3 纯反代 —— 纯反代密钥的语义补位（key_tiers=0 时补 bit3）
	//
	// 不排掉的话：贡献者每次调用都被扣一份额度 token（额度被白白扣光）；
	// 纯反代密钥则被算成「用额度包走了最高档」，明明它本来就有反代权限。
	base := c.TierMask
	if base == 0 && c.KeyType != nil && *c.KeyType == KEYTypeRelay {
		base = 1 << 3
	}
	// 档位月卡带来的位必须排掉（2026-12-05）：月卡**不是额度包**，
	// 它不扣 token，也没有「用尽」的概念。若不排掉，月卡用户每次调用
	// 高档源都会被判成「用到了额度包」→ GrantConsume 去扣一份他可能
	// 根本没有的包量，额度凭空少掉一截。
	//
	// 与上面 bit4 专享、bit3 纯反代两处补位是同一类问题：差集基准必须是
	// 「密钥勾选」而不是「生效掩码」，否则任何**不来自额度包**的授权
	// 都会被误记成额度消耗。
	return (c.EffectiveTierMask &^ base &^ c.PlanTierMask) &^ TierExclusiveBit
}

// HasExclusive 该密钥是否带「专享」（可调用自己贡献的上游账号）
//
// 供前端展示与选源阶段的贡献者优先判定。**不要**用掩码位做权限判定：
// 专享的真实授权来自 source_key_owners（见 keyowner.go 的 IsOwnContributedKey），
// 这一位只是「他有贡献」的可读投影。
func (c *Client) HasExclusive() bool {
	return c != nil && c.EffectiveTierMask&TierExclusiveBit != 0
}
