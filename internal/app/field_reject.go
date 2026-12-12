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
		cap.CanDisableKnown = true
		a.SaveThinkCapability(sourceID, model, cap)
	} else {
		// 能力未知但也确认了「不能关」：记一条最保守的能力
		a.SaveThinkCapability(sourceID, model, ThinkCapability{
			Form:            FormThinkingObject,
			CanDisable:      false,
			CanDisableKnown: true,
		})
	}
	a.MarkSemanticUnsupported(sourceID, SemThinking)
}

// thinkingDisableBlocked 判断「该源关不掉思考」是否构成需要特殊处理的情形
//
// 返回非空说明文案表示需要处理；空串表示不构成障碍（正常渲染即可）。
//
// ## 2026-11-30 修（P0，对应设计稿 D1）
//
// 旧实现只在 ensure 档丢弃字段、convert_only（**默认档**）原样透传，
// 于是「客户端明确要求不思考」+「该源支持思考但关不掉」时：
// 请求照发 → 上游忽略该字段 → 用户以为关掉了、实际仍在思考。
// 这正是 thinking_intent.go 头注释所禁止的「静默错误」。
//
// 现在分两种情况处理，二者语义完全不同：
//
//	① 该源**根本不支持思考**（FormNone / Unsupported）
//	   → 不构成障碍。上游本来就不思考，「不发思考参数」就等于关闭成功。
//
//	② 该源**支持思考但关不掉**（CanDisable=false）
//	   → 构成障碍。必须明确拒绝，除非调用方显式授权降级
//	     （client_keys.compat_json 里 thinking 策略设为 ensure/passthrough）。
//
// 实测样本（moss / api.mosi.cn，见 field_reject.go:15 的错误样例）：
// 传 thinking.type=disabled 会返回 HTTP 400 invalid_field_value，
// 属于典型的「支持但不能关」。
func (a *App) thinkingDisableBlocked(ctx AdaptContext, value any) string {
	intent, ok := value.(ThinkingIntent)
	if !ok || intent.Want != ThinkOff {
		return ""
	}
	cap := a.ResolveThinkCapability(ctx.Source, ctx.Model)

	// ① 明确不支持思考：不构成障碍（不发参数即等于关闭）
	if cap.Unsupported() {
		return ""
	}

	// 能力未知：不敢断言能否关闭，交给下游按「未知」策略处理
	if !cap.Known() {
		return ""
	}

	// ② 已知支持思考且能关：正常渲染
	if cap.CanDisable {
		return ""
	}

	// 没实测过「关不掉」就不拦：库里的档位声明只说明有哪些档位，
	// 不说明能否关闭，拿它拦请求等于把「未知」当成「不支持」。
	if !cap.CanDisableKnown {
		return ""
	}

	// ③ 支持思考但关不掉：默认必须拒绝，除非密钥显式授权降级
	policy := ctx.Compat.PolicyFor(SemThinking)
	if policy == CompatEnsure || policy == CompatPassthrough {
		// 管理员显式选择「保证可用」或「原样透传」，尊重其选择
		return ""
	}
	return "思考控制：该渠道支持思考但无法关闭（客户端通过 " + intent.Source +
		" 要求不思考）。请改用支持关闭思考的模型，或在密钥兼容设置里把 thinking 策略设为 ensure 以接受降级"
}
