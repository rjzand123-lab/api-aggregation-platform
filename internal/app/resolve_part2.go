// 本文件由 resolve.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"strings"
)

// RejectBareModelName 裸名侧无源时给出可操作提示
//
// 与 PHP reject_bare_model_name 一致：family 模式报 model_not_found，
// 其它模式报 model_prefix_required（提示必须带档位前缀）。
func (a *App) RejectBareModelName(model string, keyType *int, userID *int, tierMask *int) (string, int, string) {
	reachable := map[string]bool{}
	for _, src := range a.SourcesForUser(userID) {
		if !a.SourceRouteAllowed(keyType, src, userID, tierMask) {
			continue
		}
		if !SourceSupports(src, model) {
			continue
		}
		reachable[a.TierModelPrefix(intOf(src, "tier"))] = true
	}

	hint := "当前密钥下没有任何启用源支持该模型"
	if len(reachable) > 0 {
		hint = "该模型可用档位："
		for _, p := range a.ModelTierPrefixes() {
			if reachable[p.Prefix] {
				hint += p.Prefix + "/" + model + "  "
			}
		}
	} else if names := a.tierNamesSupportingModel(model, userID); len(names) > 0 {
		// 模型是存在的，只是本密钥的档位够不到。旧文案在这里也说「不存在」，
		// 用户会去核对模型名，白花时间（2026-12-08 实测：密钥档位被收窄后，
		// 平台对一个天天在用的模型回「不存在」）。
		hint = "该模型只在「" + strings.Join(names, " / ") + "」档有启用源，本密钥当前无权访问这些档位；" +
			"请在密钥设置里勾上对应档位，或换一把能调该档的密钥"
	}

	if a.NamingMode() == "family" {
		return "模型 \"" + model + "\" 无法匹配到任何可用的 API 源模型，请从 /v1/models 获取完整模型 ID；" + hint,
			400, "model_not_found"
	}
	prefixes := make([]string, 0, 4)
	for _, p := range a.ModelTierPrefixes() {
		prefixes = append(prefixes, p.Prefix)
	}
	return "模型名必须以档位前缀开头（" + strings.Join(prefixes, "/") + "），请从 /v1/models 获取完整模型 ID；" + hint,
		400, "model_prefix_required"
}

// SelectFamilyModel family 模式选源：档位由「密钥可达源」推导
//
// extraMask 是「仅因额外额度才解锁」的档位掩码（0 = 无额度）。
//
// 额度优先（2026-11-24 需求）：同名模型在「原等级档」与「额度解锁档」都有源时，
// 必须优先走额度解锁的那档，否则额度永远轮不到消耗。额度用尽后调用方传 0，
// 这里自然退回「取最小档位」的旧行为 = 自动回落。
func (a *App) SelectFamilyModel(model string, keyType *int, userID *int, tierMask *int, extraMask int) (map[string]any, string, int, string) {
	reachable := map[int]bool{}
	matched := ""
	cands := []string{model}
	if i := strings.Index(model, "/"); i >= 0 {
		cands = append(cands, model[i+1:])
	}
	for _, cand := range cands {
		for _, src := range a.SourcesForUser(userID) {
			if !a.SourceRouteAllowed(keyType, src, userID, tierMask) {
				continue
			}
			if !SourceSupports(src, cand) {
				continue
			}
			reachable[intOf(src, "tier")] = true
			matched = cand
		}
	}
	if matched == "" {
		msg, code, typ := a.RejectBareModelName(model, keyType, userID, tierMask)
		return nil, "", code, typ + "|" + msg
	}
	// RelayAllowed 必须在这里定出来（2026-11-25 修复）：
	// 不传的话 SelectCtx.RelayAllowed=false，SourceCandidates 里
	// SourceRouteAllowedRelay 会把反代源整体过滤掉 → ctx.TierHint=4 时
	// 「该档位无可用源」→ 下面的放开档位重选又退回免费源，
	// 表现为「反代额度明明有、却始终走免费档」。
	//
	// 注意这里不能直接调 a.UserRelayAllowed(userID) 之外的推导：
	// 该函数已含「等级>=4 或 持有效反代额度」，与 buildClient 的
	// RelayAllowed 口径一致（超级密钥走 keyType==nil 的放行分支）。
	ctx := SelectCtx{
		KeyType:       keyType,
		UserID:        userID,
		TierMask:      tierMask,
		ExtraTierMask: extraMask,
		RelayAllowed:  a.userRelayAllowed(userID),
	}
	if len(reachable) > 1 {
		// 同名模型跨多个档位都有可用源时，**不再报错**。
		//
		// 原实现在这里返回 400 model_tier_ambiguous，要求「改用带档位前缀调用」——
		// 等于把 family 模式（对外 ID 形如 deepseek/xxx，本身不携带档位）打回档位
		// 语义，用户明明设了模型族却被要求写「免费/xxx」。
		//
		// 不报错的依据：档位权限已经由 SourceRouteAllowed(keyType/tierMask) 过滤过，
		// 能进 reachable 的档位都是该密钥有权访问的，任选其一都合法。
		//
		// 取档规则（2026-11-24 改，2026-11-25 补反代档）：
		//   ① 有额度解锁的档位可达 → 优先取额度档（额度优先消耗）
		//   ② 否则取**最小档位**（最宽松/最便宜的那档），让选源结果可预测，
		//      避免同名模型随机落到贵的档位。
		// 额度用尽后 extraMask=0 → 走 ② = 自动回落，无需额外补偿逻辑。
		//
		// **反代档必须单独处理（2026-11-25 修复）**：
		// 原条件 `t < 0 || t > 3` 把 tier=4（反代）排除在额度优先之外。
		// 而「仅反代额度」（user_extra_grants.tier_mask=16）恰恰只有 tier=4 可用，
		// 于是 ① 永远选不到 → 落到 ② 取最小档 = tier=0 的免费源。
		// 这就是「免费用户拿了反代额度，却一直走免费档」的真正原因
		// （family 模式走的是本函数，不经过 SourceCandidatesSort 的排序）。
		//
		// 反代档在掩码里用 TierRelayBit（bit4），与 tier 值 4 不是一回事，
		// 因此这里用 tier==TierRelay 单独映射到位掩码判定。
		target := -1
		if extraMask != 0 {
			for t := range reachable {
				if !tierUnlockedByExtra(t, extraMask) {
					continue
				}
				// 反代档优先级最高：它是「渠道类型」而非模型档位，
				// 用户拿到的反代额度就该先用在反代源上。
				if t == TierRelay {
					target = TierRelay
					break
				}
				if target < 0 || target == TierRelay || t > target {
					target = t
				}
			}
		}
		if target < 0 {
			for t := range reachable {
				if target < 0 || t < target {
					target = t
				}
			}
		}
		ctx.TierHint = &target
	}
	src := a.PickSource(matched, ctx)
	if src == nil && ctx.TierHint != nil {
		// 该档位此刻没有可用源（全部冷却/限流）：放开档位重选一次，
		// 否则会把「换一档就能成功」误报成 503 没有可用源。
		src = a.PickSource(matched, SelectCtx{
			KeyType: keyType, UserID: userID, TierMask: tierMask, ExtraTierMask: extraMask,
			// 同样要带反代权限，否则回落重选时反代源又被过滤掉，
			// 反代额度用户会直接掉回免费档（正是本 bug 的第二个表现）。
			RelayAllowed: a.userRelayAllowed(userID),
		})
	}
	if src == nil {
		return nil, "", 503, "no_source_available|模型 \"" + matched + "\" 没有可用的 API 源（不存在、已禁用或已限流）"
	}
	return src, matched, 0, ""
}

// tierNamesSupportingModel 该模型在哪些档位有启用源（**不看密钥掩码**）
//
// 只用于报错文案：告诉用户「模型在，但你的密钥够不到」。
// 不复用调用方传进来的 reachable —— 那个已经被掩码过滤过，
// 恰恰会在「模型存在、密钥无权」时为空，也就分不清两种原因。
func (a *App) tierNamesSupportingModel(model string, userID *int) []string {
	var seen [TierMax + 1]bool
	for _, src := range a.SourcesForUser(userID) {
		if !SourceSupports(src, model) {
			continue
		}
		if t := TierEffective(intOf(src, "tier")); t >= 0 && t <= TierMax {
			seen[t] = true
		}
	}
	out := make([]string, 0, TierMax+1)
	for t := 0; t <= TierMax; t++ {
		if seen[t] {
			out = append(out, TierName(t))
		}
	}
	return out
}

// tierUnlockedByExtra 某档位是否由「额外额度」解锁（含反代档）
//
// **2026-11-27 口径变更**：反代档（tier=4）已等同最高档（见 tiers.go 的
// TierEffective），因此它按 bit3 判定，不再走 TierRelayBit（bit4）。
//
// 为什么不再用 bit4：需求「勾了最高就能调反代」之后，反代渠道的访问权
// 由最高档位掩码决定，额度若仍用 bit4 授予，就会出现「额度发了但
// 掩码里 bit3 没给 → 反代渠道依旧不可达」的错位。统一到 bit3 后，
// 「发一份最高档额度」就能同时解锁最高档模型与反代渠道，语义一致。
func tierUnlockedByExtra(tier, extraMask int) bool {
	if extraMask == 0 {
		return false
	}
	if tier < 0 || tier > TierRelay {
		return false
	}
	// 反代档归一到最高档（3）再取位
	return extraMask&(1<<uint(TierEffective(tier))) != 0
}
