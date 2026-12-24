// 选源与模型可用性判定：按 model_bindings_source 三态感知绑定表（new/legacy/both）。
package app

import "strings"

// selectorSupportsModel 纯函数：按绑定来源三态判断源是否接该模型。
//
//	new    仅绑定命中或 models 含 "*"
//	legacy 旧 SourceSupports（models 列表/别名/通配）
//	both   两者并集，迁移期不减少候选
func selectorSupportsModel(mode string, src map[string]any, model string, bindingHit func() bool) bool {
	switch mode {
	case "legacy":
		return SourceSupports(src, model)
	case "new":
		return sourceBindingSupports(src, model, bindingHit)
	default:
		return sourceBindingSupports(src, model, bindingHit) || SourceSupports(src, model)
	}
}

// sourceBindingSupports models 含 "*" 的通配源保持接受任意模型；否则要求绑定命中。
func sourceBindingSupports(src map[string]any, model string, bindingHit func() bool) bool {
	if hasWildcard(jsonStrings(strOf(src, "models"))) {
		return true
	}
	return bindingHit != nil && bindingHit()
}

// sourceSupportsModel App 入口：绑定查询走 ResolveUpstreamModel（渠道+供应商范围、启用、按 priority）。
func (a *App) sourceSupportsModel(src map[string]any, model string) bool {
	if src == nil {
		return false
	}
	mode := a.ModelBindingsSource()
	sid := intOf(src, "id")
	var hit func() bool
	if sid > 0 {
		pm := strings.TrimSpace(model)
		hit = func() bool {
			_, ok := a.ResolveUpstreamModel(sid, pm)
			return ok
		}
	}
	return selectorSupportsModel(mode, src, model, hit)
}
