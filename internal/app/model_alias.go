// 模块 F：源级模型别名（跨上游同名故障转移）。
//
// 要解决的问题：同一个模型在不同上游的名字往往不一样。
//   - 日日新上游里它就叫 deepseek-flash
//   - 魔塔/魔搭上游里它叫 DeepSeek-V4.1-Flash-1017
//   - 官方上游可能又是另一个名字
// 若客户端必须按各家真实名字请求，就无法把它们当成「同一个模型」做故障转移：
// A 家被限流时只能报错，不能自动去 B 家。
//
// 这里的做法：在**源上**给某个模型填一个别名（对外统一名）。
//   api_sources.model_aliases = {"源内模型名": "对外别名"}
//   {"deepseek-v4.1-flash": "deepseek-flash"}
//
// 于是多个源声明同一个别名，就天然组成一个故障转移组：
//   客户端只请求 deepseek-flash
//     → 源 9（真名就叫 deepseek-flash）直接用
//     → 源 75（真名 deepseek-v4.1-flash，别名 deepseek-flash）落源时换成真名
//   某一条的密钥被限流/用满时，现有的 failover 遍历会自动打另一条。
//
// 三条硬约束（都为了「不会出问题」）：
//  1. 别名不含 "/"：档位前缀（free/xxx）与族名前缀都靠 "/" 分隔解析，
//     别名带斜杠会被 SplitModelPrefix 剥掉，出现「配了别名却永远解析不到」。
//  2. 同一源内两个模型不得映射到同一个别名：否则落源时无法确定该用哪个模型。
//  3. 没配别名的源/模型，行为与引入本模块之前**逐字节一致**——别名表为空时
//     所有函数立即返回原值，不产生任何额外语义。
//
// 关联：sourcemanage.go（保存时校验）、sources.go（SourceMapModel 落源换名）、
// selector.go（候选过滤认别名）、models.go（/v1/models 用别名对外展示）、
// abilities.go（路由索引纳入别名）。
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

// SourceRequestModelName 请求名 → 本源内的模型名（仅别名层，不含 model_map）
//
// 用途：计费/统计要按「源内真实模型」算单价，而不是按别名算。
// 真名优先：请求名若已是本源真实模型名，不做任何转换。
func SourceRequestModelName(src map[string]any, requested string) string {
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
