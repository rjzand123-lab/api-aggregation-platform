// 调度过滤策略：能力匹配(10)、手动指定(20)、用户等级路由(40)。
package app

import "strings"

// applyCapabilityStrategy order 10：HasVision 需视觉能力；能力未知不做判定。
func applyCapabilityStrategy(ctx *DispatchContext, cands []DispatchCandidate) []DispatchCandidate {
	if ctx == nil || !ctx.Req.HasVision {
		return cands
	}
	out := make([]DispatchCandidate, 0, len(cands))
	for _, c := range cands {
		if !ctx.channelSupportsVision(c.Channel, c.ChannelID) {
			ctx.exclude("channel", c.ChannelID, "vision_unsupported", "渠道/模型不支持视觉输入")
			continue
		}
		out = append(out, c)
	}
	return out
}

// applyManualStrategy order 20：只保留手动指定目标；熔断/冷却（order 50）仍生效。
func applyManualStrategy(ctx *DispatchContext, cands []DispatchCandidate) []DispatchCandidate {
	if ctx == nil || ctx.Req.Manual == nil {
		return cands
	}
	t := ctx.Req.Manual
	if t.ProviderID <= 0 && t.ChannelID <= 0 && t.AccountID <= 0 && strings.TrimSpace(t.AccountKey) == "" {
		return cands
	}
	out := make([]DispatchCandidate, 0, 1)
	for _, c := range cands {
		if t.ProviderID > 0 && c.ProviderID != t.ProviderID {
			continue
		}
		if t.ChannelID > 0 && c.ChannelID != t.ChannelID {
			continue
		}
		if t.AccountID > 0 && c.AccountID != t.AccountID {
			continue
		}
		if want := strings.TrimSpace(t.AccountKey); want != "" && c.AccountKey != want {
			continue
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		scope, id := "channel", t.ChannelID
		if id <= 0 && t.AccountID > 0 {
			scope, id = "account", t.AccountID
		}
		if id > 0 {
			ctx.exclude(scope, id, "manual_unavailable", "手动指定目标当前不可用")
		}
	}
	return out
}

// applyTierStrategy order 40：按 TierMask/档位约束过滤（与渠道鉴权同源）。
func applyTierStrategy(ctx *DispatchContext, cands []DispatchCandidate) []DispatchCandidate {
	if ctx == nil {
		return cands
	}
	req := &ctx.Req
	out := make([]DispatchCandidate, 0, len(cands))
	for _, c := range cands {
		src := c.Channel
		if src == nil {
			out = append(out, c)
			continue
		}
		if req.TierHint != nil && intOf(src, "tier") != *req.TierHint {
			ctx.exclude("channel", c.ChannelID, "tier_denied", "档位不满足显式档位约束")
			continue
		}
		if ctx.App != nil {
			if !ctx.App.SourceRouteAllowedRelay(req.KeyType, src, ctx.userIDPtr(), req.TierMask, req.RelayAllowed) {
				ctx.exclude("channel", c.ChannelID, "tier_denied", "密钥档位/权限不允许")
				continue
			}
		} else if req.TierMask != nil {
			if tier := TierEffective(intOf(src, "tier")); tier >= 0 && tier <= TierMax && !KeyMaskAllowsTier(*req.TierMask, tier) {
				ctx.exclude("channel", c.ChannelID, "tier_denied", "密钥档位/权限不允许")
				continue
			}
		}
		out = append(out, c)
	}
	return out
}
