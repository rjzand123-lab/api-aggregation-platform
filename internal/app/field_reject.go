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

// thinkingDisableGuard 客户端要关思考、但该源能力确认为不能关时，给出拒绝
//
// 返回空串表示不拦（能力未知，或客户端没要求关闭）。
func (a *App) thinkingDisableGuard(ctx AdaptContext, value any) (string, string) {
	intent, ok := value.(ThinkingIntent)
	if !ok || intent.Want != ThinkOff {
		return "", ""
	}
	cap := a.ResolveThinkCapability(ctx.Source, ctx.Model)
	if !cap.Known() || cap.CanDisable {
		return "", ""
	}
	return a.thinkingDisableRejectMessage(ctx.Model, intent.Source)
}

// thinkingDisableRejectMessage 构造「不能关闭思考」的拒绝文案与引导
//
// 文案分两段：前半说清事实，后半告诉用户去哪操作（可被前端直接展示）。
func (a *App) thinkingDisableRejectMessage(model, via string) (string, string) {
	msg := "模型 " + model + " 所在渠道不支持关闭思考" +
		"（客户端通过 " + via + " 要求不思考）"
	hint := "请在后台「密钥管理」中为该密钥启用兼容模式（舍弃思考字段后继续使用），" +
		"或改用支持关闭思考的模型"
	return msg, hint
}
