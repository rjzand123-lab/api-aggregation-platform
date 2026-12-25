// 调度健康与限额策略：健康度(50)、并发上限(60)、RPM/TPM(70)。
package app

// applyHealthStrategy order 50：熔断/冷却/过期/降级（候选构建后状态可能变化，再过滤一次）。
func applyHealthStrategy(ctx *DispatchContext, cands []DispatchCandidate) []DispatchCandidate {
	if ctx == nil {
		return cands
	}
	out := make([]DispatchCandidate, 0, len(cands))
	for _, c := range cands {
		if c.healthChecked {
			out = append(out, c)
			continue
		}
		src := c.Channel
		if src != nil {
			if intOf(src, "status") != 1 {
				ctx.exclude("channel", c.ChannelID, "disabled", "渠道已停用")
				continue
			}
			if ctx.sourceCooldown(c.ChannelID) {
				ctx.exclude("channel", c.ChannelID, "cooldown", "渠道冷却中")
				continue
			}
			if !ctx.circuitAllow("provider", c.ProviderID) {
				ctx.exclude("provider", c.ProviderID, "circuit_open", "供应商熔断中")
				continue
			}
			if !ctx.circuitAllow("channel", c.ChannelID) {
				ctx.exclude("channel", c.ChannelID, "circuit_open", "渠道熔断中")
				continue
			}
		}
		if c.Account != nil {
			acctID := c.AccountID
			if intOf(c.Account, "enabled") != 1 {
				ctx.exclude("account", acctID, "disabled", "账号已停用")
				continue
			}
			lim := AccountLimitsFromRow(c.Account)
			if lim.ExpiresAt != nil {
				if t, ok := parseExpiresAtTime(*lim.ExpiresAt); ok && !t.After(ctx.Now) {
					ctx.exclude("account", acctID, "expired", "账号已过期")
					continue
				}
			}
			if intOf(c.Account, "consecutive_fail") >= SourceKeyMaxFail {
				ctx.exclude("account", acctID, "degraded", "连续失败已降级")
				continue
			}
			if ctx.keyCooldown(acctID) {
				ctx.exclude("account", acctID, "cooldown", "账号限流冷却中")
				continue
			}
			if ctx.quotaCooldown(src, c.Account) {
				ctx.exclude("account", acctID, "cooldown", "账号额度耗尽冷却中")
				continue
			}
			if ctx.creditExhausted(src, c.Account) {
				ctx.exclude("account", acctID, "cooldown", "账号积分用完")
				continue
			}
			if !ctx.circuitAllow("account", acctID) {
				ctx.exclude("account", acctID, "circuit_open", "账号熔断中")
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// applyConcurrencyStrategy order 60：账号 max_concurrency / 渠道 max_conns 达限排除。
func applyConcurrencyStrategy(ctx *DispatchContext, cands []DispatchCandidate) []DispatchCandidate {
	if ctx == nil {
		return cands
	}
	out := make([]DispatchCandidate, 0, len(cands))
	for _, c := range cands {
		if c.Channel != nil && !c.channelConcChecked {
			if maxConns := intOf(c.Channel, "max_conns"); maxConns > 0 && !ctx.channelConcurrencyOK(c.ChannelID, maxConns) {
				ctx.exclude("channel", c.ChannelID, "concurrency_limit", "渠道并发已达 max_conns="+Itoa(maxConns))
				continue
			}
		}
		lim := AccountLimitsFromRow(c.Account)
		if c.AccountID > 0 && lim.MaxConcurrency != nil && *lim.MaxConcurrency > 0 {
			cur := ctx.accountConcurrency(c.AccountID)
			c.Concurrency = cur
			if cur >= *lim.MaxConcurrency {
				ctx.exclude("account", c.AccountID, "concurrency_limit", "账号并发已达 max_concurrency="+Itoa(*lim.MaxConcurrency))
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// applyRateStrategy order 70：账号 RPM/TPM 超限排除（Redis 不可用放行）。
func applyRateStrategy(ctx *DispatchContext, cands []DispatchCandidate) []DispatchCandidate {
	if ctx == nil {
		return cands
	}
	out := make([]DispatchCandidate, 0, len(cands))
	for _, c := range cands {
		if c.rateChecked || c.AccountID <= 0 {
			out = append(out, c)
			continue
		}
		lim := AccountLimitsFromRow(c.Account)
		if lim.RPMLimit != nil && ctx.rpmExceeded(c.AccountID, lim.RPMLimit) {
			ctx.exclude("account", c.AccountID, "rpm_limit", "账号 RPM 已达上限 "+Itoa(*lim.RPMLimit))
			continue
		}
		if lim.TPMLimit != nil && !ctx.tpmAllowed(c.AccountID, lim.TPMLimit) {
			ctx.exclude("account", c.AccountID, "tpm_limit", "账号 TPM 已达上限 "+Itoa(*lim.TPMLimit))
			continue
		}
		out = append(out, c)
	}
	return out
}
