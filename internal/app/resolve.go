// 模型名解析与对外可见清单。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"strings"
)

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
	// 别名表：alias → model_name。
	// 详细决策记录已移入知识库与提交说明。
	if rows, err := a.DB.Query("SELECT alias, model_name FROM model_aliases"); err == nil {
		for _, r := range rows {
			al := strOf(r, "alias")
			md := strOf(r, "model_name")
			if al == "" || md == "" {
				continue
			}
			alias[al] = md
		}
	}
	// aliasTier 恒为空（上表无 tier 列）。保留这个返回值只为不扩散改动到
	// ResolveRequest 的签名；别名命中时 Tier 因此恒为 nil，语义上正确：
	// 别名只是换名字，不改变档位约束。
	return catalog, alias, aliasTier
}

// modelResolveSourceSupports 是否有启用源支持该模型（保留原始名）
func (a *App) modelResolveSourceSupports(model string) bool {
	for _, src := range a.SourcesEnabled() {
		if a.sourceSupportsModel(src, model) {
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

// ---- 合并自 resolve_part2.go ----

// 本文件由 resolve.go 按职责拆分而来（原文件超 200 行硬上限）。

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
		if !a.sourceSupportsModel(src, model) {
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
// 详细决策记录已移入知识库与提交说明。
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
			if !a.sourceSupportsModel(src, cand) {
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
	// 详细决策记录已移入知识库与提交说明。
	ctx := SelectCtx{
		KeyType:       keyType,
		UserID:        userID,
		TierMask:      tierMask,
		ExtraTierMask: extraMask,
		RelayAllowed:  a.userRelayAllowed(userID),
	}
	if len(reachable) > 1 {
		// 同名模型跨多个档位都有可用源时，**不再报错**。
		// 详细决策记录已移入知识库与提交说明。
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
		if !a.sourceSupportsModel(src, model) {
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
// 详细决策记录已移入知识库与提交说明。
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
