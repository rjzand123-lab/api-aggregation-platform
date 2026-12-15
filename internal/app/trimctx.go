// 请求内私有键：把「本次是否允许裁剪」跨层传给协议构造层。
//
// 2026-12-15 起主链路与协议层都不再按估算提前裁剪，这个开关已无消费方；
// 保留注入与剔除是为了不牵动探测/校验等路径的调用签名，且私有键必须
// 在发上游前剔掉（见 upstream_part2.go 的 StripTrimCtx）。
package app

// trimCtxKey 是 body 里的私有键名，前缀双下划线避免与业务字段冲突。
const trimCtxKey = "__app_trim_allowed"

// SetTrimCtx 把「本次请求是否允许裁剪」写进 body（由主链路调用）。
func SetTrimCtx(body map[string]any, allowed bool) {
	if body == nil {
		return
	}
	body[trimCtxKey] = allowed
}

// CtxTrimAllowedFor 读取 SetTrimCtx 注入的值。
//
// body 里没有该键时回落到全局开关（探测/校验等无用户上下文的路径）。
func (a *App) CtxTrimAllowedFor(body map[string]any) bool {
	if body != nil {
		if v, ok := body[trimCtxKey].(bool); ok {
			return v
		}
	}
	return a.CtxTrimAccepted()
}

// StripTrimCtx 从 body 删除私有键（发上游前调用，防止泄漏）。
func StripTrimCtx(body map[string]any) {
	if body != nil {
		delete(body, trimCtxKey)
	}
}