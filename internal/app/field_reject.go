// 上游拒绝识别与学习
//
// 为什么要专门识别：网关按客户端意图翻译后，上游可能明确拒绝——
// 这不是网关翻译错了，而是该源**确实没这个能力**。
// 识别出来后做两件事：
//  1. 记住该源不支持关闭思考（下次直接拒绝，不再白打一次上游）
//  2. 给客户端一条能看懂、能操作指引的错误
package app

// ThinkingDisableRejected 判断上游错误是否明确表示「不支持关闭思考」
//
// 实测样例（moss / api.mosi.cn）：
//
//	{"error":{"message":"Nex request rejected: Nex does not support disabling thinking",...}}
func ThinkingDisableRejected(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	low := lowerTrim(string(body))
	for _, kw := range []string{
		"does not support disabling thinking",
		"cannot disable thinking",
		"thinking cannot be disabled",
		"不支持关闭思考",
		"无法关闭思考",
		"thinking is required",
	} {
		if k := lowerTrim(kw); k != "" && containsFold(low, k) {
			return true
		}
	}
	return false
}

// containsFold 大小写不敏感包含（调用方已 lowerTrim，这里保持简单）
func containsFold(haystack, needle string) bool {
	if needle == "" {
		return false
	}
	hlen, nlen := len(haystack), len(needle)
	if nlen > hlen {
		return false
	}
	for i := 0; i+nlen <= hlen; i++ {
		if haystack[i:i+nlen] == needle {
			return true
		}
	}
	return false
}

// recordThinkingDisableUnsupported 记住该源不支持关闭思考
//
// 同时把 thinkcap 的 CanDisable 置为 false，让后续请求直接走 Reject 分支。
func (a *App) recordThinkingDisableUnsupported(sourceID int, model string) {
	if sourceID <= 0 {
		return
	}
	cap := a.CachedThinkCapability(sourceID, model)
	if cap.Known() {
		cap.CanDisable = false
		a.SaveThinkCapability(sourceID, model, cap)
	} else {
		// 能力未知但也确认了「不能关」：记一条最保守的能力
		a.SaveThinkCapability(sourceID, model, ThinkCapability{
			Form:       FormThinkingObject,
			CanDisable: false,
		})
	}
	a.MarkSemanticUnsupported(sourceID, SemThinking)
}

// thinkingDisableBlocked 判断「该源关不掉思考」是否构成需要特殊处理的情形
//
// 返回非空说明文案表示需要处理；空串表示不构成障碍（正常渲染即可）。
//
// 为什么不再直接拒绝：三档策略里 ensure（默认）要保证请求可用，
// 关不掉思考时丢弃思考控制即可，没必要让整条请求 400；
// 只有 convert_only / passthrough 才把结果交给上游裁决。
func (a *App) thinkingDisableBlocked(ctx AdaptContext, value any) string {
	intent, ok := value.(ThinkingIntent)
	if !ok || intent.Want != ThinkOff {
		return ""
	}
	cap := a.ResolveThinkCapability(ctx.Source, ctx.Model)
	if !cap.Known() || cap.CanDisable {
		return ""
	}
	return "思考控制：该渠道无法关闭思考（客户端通过 " + intent.Source + " 要求不思考）"
}
