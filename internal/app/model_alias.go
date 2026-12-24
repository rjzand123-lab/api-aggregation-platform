// 模块 F：源级模型别名（跨上游同名故障转移）：api_sources.model_aliases = {源内模型名: 对外别名}，
// 多个源声明同一别名即组成故障转移组；约束：别名不含 '/'、同源两模型不映射同一别名、
// 未配别名的源/模型行为与改造前逐字节一致。关联：sourcemanage/selector/models/abilities。
package app

import "strings"

// AliasMaxLen 别名最大长度（与 api_sources.models 里的模型名同量级，便于统一处理）
const AliasMaxLen = 191

// SourceAliasMap 读源的别名表：源内模型名 → 对外别名
//
// 字段缺失/为空/JSON 非法一律返回空 map（调用方无需判空，等价「没配别名」）。
func SourceAliasMap(src map[string]any) map[string]string {
	if src == nil {
		return nil
	}
	raw := strings.TrimSpace(strOf(src, "model_aliases"))
	if raw == "" || raw == "null" || raw == "{}" {
		return nil
	}
	m := jsonMap(raw)
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for model, alias := range m {
		model = strings.TrimSpace(model)
		alias = strings.TrimSpace(alias)
		// 空值、以及「别名 == 模型名」都视为没配（等同无别名，避免多余分支）
		if model == "" || alias == "" || model == alias {
			continue
		}
		out[model] = alias
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// SourceModelByAlias 别名反查：本源哪个模型声明了这个别名
//
// 返回 (源内模型名, 是否命中)。先精确匹配，再大小写不敏感匹配一次
// （模型名大小写在各家上游并不统一：DeepSeek-V4-Flash vs deepseek-v4-flash）。
func SourceModelByAlias(src map[string]any, alias string) (string, bool) {
	am := SourceAliasMap(src)
	if am == nil {
		return "", false
	}
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return "", false
	}
	for model, a := range am {
		if a == alias {
			return model, true
		}
	}
	low := strings.ToLower(alias)
	for model, a := range am {
		if strings.ToLower(a) == low {
			return model, true
		}
	}
	return "", false
}

// SourceDeclaresRealModel 该名字是否是本源 models 里的真实模型名（大小写不敏感）
//
// 这是「真名优先于别名」的判据：若请求名既是别名又是本源另一个模型的真名，
// 必须按真名走——否则只配了一个别名，就能把请求劫持到别的模型上。
func SourceDeclaresRealModel(src map[string]any, model string) bool {
	model = strings.TrimSpace(model)
	if model == "" {
		return false
	}
	low := strings.ToLower(model)
	for _, m := range jsonStrings(strOf(src, "models")) {
		if m == model {
			return true
		}
		if strings.ToLower(m) == low {
			return true
		}
	}
	return false
}

// legacyAliasModelName 请求名 → 本源内的模型名（仅旧别名列，不含 model_map）
//
// 仅供身份解析器在 legacy/both 回退时使用；新代码必须经 ResolveModelIdentity/For。
func legacyAliasModelName(src map[string]any, requested string) string {
	if SourceDeclaresRealModel(src, requested) {
		return requested
	}
	if model, ok := SourceModelByAlias(src, requested); ok {
		return model
	}
	return requested
}

// SourceModelAliasOf 源内模型名 → 它的对外别名（未配置返回空串）
//
// 用途：/v1/models 对外展示别名、后台列表显示「真名 → 别名」。
func SourceModelAliasOf(src map[string]any, model string) string {
	am := SourceAliasMap(src)
	if am == nil {
		return ""
	}
	if a, ok := am[model]; ok {
		return a
	}
	low := strings.ToLower(strings.TrimSpace(model))
	for m, a := range am {
		if strings.ToLower(m) == low {
			return a
		}
	}
	return ""
}
