// Client 的档位派生：ExtraOnlyTierMask 与 HasExclusive。
package app

// ExtraOnlyTierMask 仅因额外额度才解锁的档位；新口径下密钥档位固定为 key_tiers，
// 正常路径恒为 0。保留差集公式兼容历史手工构造的 Client。
func (c *Client) ExtraOnlyTierMask() int {
	if c == nil {
		return 0
	}
	// 基准是「密钥勾选」。专享位由贡献者身份派生，不属于额度包，必须排掉；
	// 月卡也不再扩大生效档位，但这里仍显式扣除以兼容历史手工构造的数据。
	base := c.TierMask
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
