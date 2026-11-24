// 模型名解析与对外可见清单。
//
// 对齐 PHP common/model-resolve.php：
//   - family 模式下裸名/族前缀走源推导
//   - 别名表（model_aliases）优先，其次目录（model_catalog），再次大小写变体
//   - 目录 status=0 → 已下架（503 no_source_available）
//   - 目录与启用源都没有 → 不存在（400 model_not_found）
//
// 重要：目录/别名表不做跨请求缓存。后台把模型 status 置 0 后必须立刻从列表消失、
// 请求立刻报已下架。每请求只多两条小查询，换取零缓存失效逻辑。
package app

import "strings"

// ResolveResult 解析结果
type ResolveResult struct {
	Model string
	Tier  *int
}

// ModelResolveMaps 读目录与别名表（每请求读，不缓存）
func (a *App) ModelResolveMaps() (catalog map[string]bool, alias map[string]string, aliasTier map[string]int) {
	catalog = map[string]bool{}
	alias = map[string]string{}
	aliasTier = map[string]int{}

	if rows, err := a.DB.Query("SELECT model_name FROM model_catalog"); err == nil {
		for _, r := range rows {
			catalog[strOf(r, "model_name")] = true
		}
	}
	// 别名表：alias → model（并记录该别名强制绑定的档位，若有）
	if rows, err := a.DB.Query("SELECT * FROM model_aliases"); err == nil {
		for _, r := range rows {
			al := strOf(r, "alias")
			md := strOf(r, "model")
			if al == "" || md == "" {
				continue
			}
			alias[al] = md
			if v, ok := r["tier"]; ok && v != nil {
				aliasTier[al] = intOf(r, "tier")
			}
		}
	}
	return catalog, alias, aliasTier
}

// modelResolveSourceSupports 是否有启用源支持该模型（保留原始名）
func (a *App) modelResolveSourceSupports(model string) bool {
	for _, src := range a.SourcesEnabled() {
		if SourceSupports(src, model) {
			return true
		}
	}
	return false
}

// ResolveRequest 请求名 → (裸模型名, 强制档位)
func (a *App) ResolveRequest(raw string) ResolveResult {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ResolveResult{Model: ""}
	}
	catalog, alias, aliasTier := a.ModelResolveMaps()
	lower := strings.ToLower(raw)

	// 别名精确 / 大小写
	if m, ok := alias[raw]; ok {
		return ResolveResult{Model: m, Tier: tierPtr(aliasTier, raw)}
	}
	if m, ok := findCIAlias(alias, lower); ok {
		return ResolveResult{Model: m, Tier: tierPtr(aliasTier, raw)}
	}
	// 目录精确 / 大小写
	if catalog[raw] {
		return ResolveResult{Model: raw}
	}
	if m, ok := findCIKey(catalog, lower); ok {
		return ResolveResult{Model: m}
	}
	// 启用源直接支持
	if a.modelResolveSourceSupports(raw) {
		return ResolveResult{Model: raw}
	}
	// 剥前缀后再解析一次（旧前缀 ID 不会因为模型改名而 404）
	stripped, tier := a.SplitModelPrefix(raw)
	if tier != nil {
		sLower := strings.ToLower(stripped)
		name := stripped
		if v, ok := alias[stripped]; ok {
			name = v
		} else if v, ok := findCIAlias(alias, sLower); ok {
			name = v
		} else if catalog[stripped] {
			name = stripped
		} else if v, ok := findCIKey(catalog, sLower); ok {
			name = v
		}
		return ResolveResult{Model: name, Tier: tier}
	}
	if stripped != raw {
		sLower := strings.ToLower(stripped)
		name := stripped
		if v, ok := alias[stripped]; ok {
			name = v
		} else if v, ok := findCIAlias(alias, sLower); ok {
			name = v
		} else if catalog[stripped] {
			name = stripped
		} else if v, ok := findCIKey(catalog, sLower); ok {
			name = v
		}
		return ResolveResult{Model: name}
	}
	return ResolveResult{Model: raw}
}

func tierPtr(m map[string]int, k string) *int {
	if v, ok := m[k]; ok {
		t := v
		return &t
	}
	return nil
}

func findCIAlias(m map[string]string, lowerKey string) (string, bool) {
	for k, v := range m {
		if strings.ToLower(k) == lowerKey {
			return v, true
		}
	}
	return "", false
}

func findCIKey(m map[string]bool, lowerKey string) (string, bool) {
	for k := range m {
		if strings.ToLower(k) == lowerKey {
			return k, true
		}
	}
	return "", false
}

// GuardError 裸名可用性守卫
//
// 返回 (错误信息, 状态码, 错误类型)；空串表示通过。
func (a *App) GuardError(model string) (string, int, string) {
	// 目录状态：1=可见 0=隐藏 不存在=未知
	state := -1
	if row, err := a.DB.QueryRow(
		"SELECT status FROM model_catalog WHERE model_name = ? LIMIT 1", model); err == nil && row != nil {
		state = intOf(row, "status")
	}
	if state == 1 {
		return "", 0, ""
	}
	if state == 0 {
		return "模型 \"" + model + "\" 已下架或暂不可用，请从 /v1/models 获取当前可用模型",
			503, "no_source_available"
	}
	if !a.modelResolveSourceSupports(model) {
		return "模型 \"" + model + "\" 不存在，请从 /v1/models 获取可用模型名",
			400, "model_not_found"
	}
	return "", 0, ""
}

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
