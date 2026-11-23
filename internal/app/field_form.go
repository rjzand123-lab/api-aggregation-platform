// 字段形态记忆：某源对某语义认哪一种字段形态
//
// 三级来源（优先级从高到低）：
//
//	① 探测缓存（redis fldform / thinkcap）  —— 最准
//	② 内置基线（field_baseline.go）          —— 按协议推断
//	③ 未知（返回空串）                       —— 调用方保守处理
package app

import (
	"strings"
)

// fieldFormKey 某源对某语义的字段形态缓存键
func fieldFormKey(sourceID int, sem string) string {
	return "fldform:" + itoa(sourceID) + ":" + sem
}

// CachedFieldForm 读该源对某语义的字段形态（无记录返回空串=未知）
func (a *App) CachedFieldForm(sourceID int, sem string) string {
	if sourceID <= 0 || sem == "" {
		return ""
	}
	v, err := a.Redis.Get(fieldFormKey(sourceID, sem))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

// SaveFieldForm 记住该源对某语义的字段形态
//
// TTL 24h：上游可能升级（以前不认的字段后来认了），不宜永久固化。
func (a *App) SaveFieldForm(sourceID int, sem, form string) {
	if sourceID <= 0 || sem == "" || form == "" {
		return
	}
	a.Redis.SetEX(fieldFormKey(sourceID, sem), 86400, form)
}

// fieldFormFor 取该源对某语义的字段形态
//
// 思考语义有专门的探测缓存（thinkcap），其它语义用 fldform 缓存；
// 都没有则回落到内置基线。
func (a *App) fieldFormFor(ctx AdaptContext, sem FieldSemantic) string {
	if sem == SemThinking {
		// 思考优先用能力探测结果（最准）
		cap := a.ResolveThinkCapability(ctx.Source, ctx.Model)
		if cap.Known() {
			return string(cap.Form)
		}
		// 能力未知时用基线给默认形态，让「新加源、还没探测」也有合理行为
		return BaselineFieldForm(strOf(ctx.Source, "protocol"), sem)
	}
	// 其它语义：探测缓存 → 内置基线 → 未知
	if form := a.CachedFieldForm(ctx.SourceID, string(sem)); form != "" {
		return form
	}
	return BaselineFieldForm(strOf(ctx.Source, "protocol"), sem)
}

// MarkSemanticUnsupported 记住「该源不认某语义」，后续请求直接跳过
//
// 与 markUnsupportedFields 的区别：后者记字段名（用于 400 降级），
// 这里记语义（用于流水线提前跳过，避免每次都在渲染后再撞 400）。
func (a *App) MarkSemanticUnsupported(sourceID int, sem FieldSemantic) {
	if sourceID <= 0 || sem == "" {
		return
	}
	a.markUnsupportedFields(sourceID, []string{"sem:" + string(sem)})
}
