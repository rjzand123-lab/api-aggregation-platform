package app

// 密钥级裁剪判定的跨层传递
//
// 背景：请求链路上有两个函数会删用户历史——
//   1. contexttrim_calc.go 的 ctxTrimToBudget（主链路，能直接拿到密钥）
//   2. trae_part4.go 的 TraeBuildRequest（Trae 协议，只有 src/cred/body）
//
// 第 2 个拿不到密钥，而它的裁剪由 api_sources.context_budget_chars 控制
// （该列默认 18000 字符，比窗口预算激进得多）。改造前它无条件裁剪，
// 完全绕过「接受降智」开关——同一个用户可能主链路不裁、Trae 却照裁。
//
// 为什么不给 TraeBuildRequest 加参数：BuildRequest 有 8 处调用方
// （probe/failover/contrib_verify 等探测路径），加参数要全改一遍，
// 且探测路径本来就没有用户密钥，纯属噪音。
//
// 因此改用 request-scoped 的私有键：主链路在调用 BuildRequest 前注入，
// 构造 payload 时读取并剔除，确保不会泄漏到上游请求体。

// trimCtxKey 是 body 里的私有键名，前缀双下划线避免与业务字段冲突。
const trimCtxKey = "__app_trim_allowed"

// SetTrimCtx 把「本次请求是否允许裁剪」写进 body（由主链路调用）。
//
// allowed=false 表示该密钥拒绝裁剪，两个入口都必须原样透传历史。
func SetTrimCtx(body map[string]any, allowed bool) {
	if body == nil {
		return
	}
	body[trimCtxKey] = allowed
}

// CtxTrimAllowedFor 读取 SetTrimCtx 注入的值（供协议构造层使用）。
//
// body 里没有该键时返回全局兜底：这种情况出现在探测/校验等无用户上下文的
// 路径上。探测请求本来就不该改用户历史，但也不该被裁剪判定拦住，
// 因此按「不允许裁剪」处理——探测超限会得到上游的真实错误，更诚实。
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
