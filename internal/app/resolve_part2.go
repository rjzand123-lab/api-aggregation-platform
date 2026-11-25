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
	ctx := SelectCtx{KeyType: keyType, UserID: userID, TierMask: tierMask, ExtraTierMask: extraMask}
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
		// 取档规则（2026-11-24 改）：
		//   ① 有额度解锁的档位可达 → 取其中**最高**的额度档（额度优先消耗）
		//   ② 否则取**最小档位**（最宽松/最便宜的那档），让选源结果可预测，
		//      避免同名模型随机落到贵的档位。
		// 额度用尽后 extraMask=0 → 走 ② = 自动回落，无需额外补偿逻辑。
		target := -1
		if extraMask != 0 {
			for t := range reachable {
				if t < 0 || t > 3 || extraMask&(1<<uint(t)) == 0 {
					continue
				}
				if target < 0 || t > target {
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
		})
	}
	if src == nil {
		return nil, "", 503, "no_source_available|模型 \"" + matched + "\" 没有可用的 API 源（不存在、已禁用或已限流）"
	}
	return src, matched, 0, ""
}
