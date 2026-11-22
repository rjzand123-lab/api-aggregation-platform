// 别名表的「配置层」：保存前校验、路由索引辅助、冲突提示。
//
// 与 model_alias.go 的分工：
//   model_alias.go        运行时（请求进来时怎么解释名字）——热路径，只读
//   model_alias_config.go 配置时（保存源时怎么校验、索引怎么跟着改）——冷路径
//
// 拆开的理由：两者变更理由不同。运行时逻辑跟「路由语义」变，配置校验跟
// 「后台表单能填什么」变。混在一个 280 行的文件里，改校验时要在一堆热路径
// 函数里找位置（也超过本项目 200 行的文件上限）。
package app

import "strings"

// AbilitiesWithAliases 把别名并入「源可用的模型名集合」（路由索引展开用）
//
// 输入是源的真实模型名列表，输出追加别名后的去重列表。
// 别名与真名并列保留：客户端既可以用真名（显式名字优先），也可以用别名调用。
func AbilitiesWithAliases(models []string, aliases map[string]string) []string {
	if len(aliases) == 0 {
		return models
	}
	out := make([]string, 0, len(models)+len(aliases))
	seen := make(map[string]bool, len(models)+len(aliases))
	for _, m := range models {
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	for _, a := range aliases {
		if a == "" || seen[a] {
			continue
		}
		seen[a] = true
		out = append(out, a)
	}
	return out
}

// AliasAffectsRouting 本次保存是否改变了「会影响路由索引」的别名内容
//
// 为什么需要：开着 route_use_abilities 时，选源首先按 abilities 表缩小候选。
// 别名没写进索引，就会变成「配了别名但请求 503」——索引里没有这个名字，
// 候选一开始就是空的，后面的 SourceSupports 根本没机会执行。
// 因此保存别名后必须重建该源的索引；这里先比对，避免每次保存都白跑一次全量重建。
//
// oldRaw 是保存前库里的原始 JSON 文本；newAliases 是本次归一后的表。
func AliasAffectsRouting(oldRaw string, newAliases map[string]string) bool {
	oldMap := SourceAliasMap(map[string]any{"model_aliases": oldRaw})
	if len(oldMap) != len(newAliases) {
		return true
	}
	for k, v := range newAliases {
		if oldMap[k] != v {
			return true
		}
	}
	return false
}

// NormalizeAliasMap 保存前归一化与校验别名表
//
// 返回 (归一后的表, 错误信息)。错误信息为空表示通过。
// 校验项对应文件头的三条硬约束，宁可保存时报错，也不让坏配置进库后
// 表现为「请求莫名 404 / 莫名打到另一个模型」这种极难排查的线上问题。
func NormalizeAliasMap(in map[string]string) (map[string]string, string) {
	out := make(map[string]string, len(in))
	usedAlias := make(map[string]string, len(in)) // 别名 → 源内模型名（查重）
	for model, alias := range in {
		model = strings.TrimSpace(model)
		alias = strings.TrimSpace(alias)
		if model == "" {
			continue
		}
		if alias == "" || model == alias {
			continue // 空别名 = 取消该模型的别名
		}
		if len([]rune(alias)) > AliasMaxLen {
			return nil, "别名「" + alias + "」过长（上限 " + itoa(AliasMaxLen) + " 字符）"
		}
		// 约束 1：别名不得含 "/"。档位前缀与族名前缀都靠 "/" 解析，
		// 带斜杠的别名会在 SplitModelPrefix 里被当成前缀处理，永远命中不到源。
		if strings.Contains(alias, "/") {
			return nil, "别名「" + alias + "」不能包含斜杠 /（会与档位前缀（如 free/xxx）冲突）"
		}
		if strings.EqualFold(alias, "auto") {
			return nil, "别名不能是 auto（保留给自动选源）"
		}
		// 约束 2：同一源内不允许两个模型共用一个别名
		if prev, ok := usedAlias[strings.ToLower(alias)]; ok && prev != model {
			return nil, "别名「" + alias + "」同时被模型「" + prev + "」和「" + model + "」使用，同一源内会无法确定用哪个模型"
		}
		usedAlias[strings.ToLower(alias)] = model
		out[model] = alias
	}
	if len(out) == 0 {
		return nil, ""
	}
	return out, ""
}

// SourceAliasConflicts 别名与源内模型列表的冲突检查
//
// 唯一需要提醒但**不阻止**的情况：别名恰好等于本源另一个模型的真实名。
// 那样请求该名字时，源内真名模型优先（显式名字优先于别名），别名等于失效。
// 不阻止是因为这不会产生错误请求，只是配置没生效；保存时给出提示更友好。
func SourceAliasConflicts(aliases map[string]string, models []string) []string {
	if len(aliases) == 0 || len(models) == 0 {
		return nil
	}
	real := make(map[string]bool, len(models))
	for _, m := range models {
		real[strings.ToLower(strings.TrimSpace(m))] = true
	}
	var out []string
	for model, alias := range aliases {
		if real[strings.ToLower(alias)] && strings.ToLower(alias) != strings.ToLower(model) {
			out = append(out, "别名「"+alias+"」与本源真实模型名冲突，该别名不会生效（源内真实名优先）")
		}
	}
	return out
}
