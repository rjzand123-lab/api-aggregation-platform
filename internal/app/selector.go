// 选源逻辑：候选过滤、排序、auto 随机、裸名解析。
//
// 严格对齐 PHP 的 common/source-selector.php 与 v1/model-selector.php：
// 候选顺序 = 免费优先 → 速度快优先 → priority → id，保证主源与备源口径一致。
package app

// SelectCtx 选源上下文
type SelectCtx struct {
	KeyType   *int
	UserID    *int
	TierMask  *int
	HasVision bool
	// ExtraTierMask 额外额度当前开放的档位掩码（仅「因额度才解锁」的位）
	//
	// 用途：额度优先（2026-11-24 需求）。用户持有额外额度时，若同一模型在
	// 「原等级档位」与「额度解锁档位」都有源，应优先走额度解锁的那条，
	// 否则额度永远轮不到消耗（排序是免费优先，贵的档永远排后面）。
	//
	// 传 0（或缺省）→ 完全保持原排序，旧调用点行为不变。
	// 额度用尽/过期时由调用方传 0 即可自动回到「免费优先」，不需要额外回落逻辑。
	ExtraTierMask int
	// TierHint 显式档位约束（来自「免费/模型」这类前缀）。
	// 缺这个字段会导致带前缀的调用忽略档位——实测「中等/glm-5.3-flash」
	// 在无 tier=1 源时仍被放行，而 PHP 返回 503。
	TierHint *int
	// RelayAllowed 用户是否因「等级>=4 或持有有效反代额度」而可访问反代源
	//
	// 缺省 false：不带这个字段的旧调用点行为完全不变（只有 key_type=6
	// 的密钥能进反代源），因此加字段不会无意中放权。
	RelayAllowed bool
}

// SourceCandidates 统一候选源列表：过滤（档位/权限/模型/限流/冷却）后排序
func (a *App) SourceCandidates(model string, excludeIds []int, ctx SelectCtx) []map[string]any {
	skip := make(map[int]bool, len(excludeIds))
	for _, id := range excludeIds {
		skip[id] = true
	}
	// abilities 物化索引：开关开启时先用索引缩小候选。
	// 索引未命中必须回退线性扫描——索引可能没重建、或该源是 '*' 透传源，
	// 否则会出现「明明有可用源却报 503」。
	var abilityIDs map[int]bool
	if a.RouteUseAbilities() {
		if ids, ok := a.SelectorAbilityIDs(model); ok {
			abilityIDs = ids
		}
	}

	cands := make([]map[string]any, 0, 8)
	for _, src := range a.SourcesForUser(ctx.UserID) {
		sid := intOf(src, "id")
		// 显式档位约束：只保留该档位的源
		if ctx.TierHint != nil && intOf(src, "tier") != *ctx.TierHint {
			continue
		}
		if skip[sid] {
			continue
		}
		// 索引过滤：只对「公共源」生效。用户自有源由用户端路由直接改写，
		// 没有重建钩子，用索引会漏掉它们。
		if abilityIDs != nil && src["user_id"] == nil && !abilityIDs[sid] {
			continue
		}
		if !a.SourceRouteAllowedRelay(ctx.KeyType, src, ctx.UserID, ctx.TierMask, ctx.RelayAllowed) {
			continue
		}
		if !SourceSupports(src, model) {
			continue
		}
		// 响应侧没有协议转换的渠道一律不进候选（当前只有 kiro）。
		//
		// 2026-12-07 修复（审查 06 🔴4）：这类源「能选中、能发请求」，但响应
		// 侧没有任何分派分支 —— 流式把二进制帧当「非 data: 行」全丢掉，客户端
		// 收到 200 + 空流 + [DONE]；非流式把二进制原样吐回。在**选源**这一层
		// 就跳过，用户看到的是「没有可用源」而不是一段假成功。
		if ResponseSideUnsupported(strOf(src, "protocol")) {
			continue
		}
		if a.SourceRateLimited(sid, model) {
			continue
		}
		if a.SourceCooldownActive(sid) {
			continue
		}
		cands = append(cands, src)
	}
	if len(cands) == 0 {
		return nil
	}
	return a.SourceCandidatesSort(cands, model, ctx.ExtraTierMask)
}

// PickSource 主源：排序后的第一个候选
func (a *App) PickSource(model string, ctx SelectCtx) map[string]any {
	c := a.SourceCandidates(model, nil, ctx)
	if len(c) == 0 {
		return nil
	}
	return c[0]
}

// SourceTierBlocked 是否存在「支持该模型但档位不允许」的源（用于给出 403 而非 503）
func (a *App) SourceTierBlocked(model string, ctx SelectCtx) bool {
	for _, src := range a.SourcesForUser(ctx.UserID) {
		if !SourceSupports(src, model) {
			continue
		}
		if !a.SourceRouteAllowedRelay(ctx.KeyType, src, ctx.UserID, ctx.TierMask, ctx.RelayAllowed) {
			return true
		}
	}
	return false
}
