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
