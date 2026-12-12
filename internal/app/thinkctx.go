package app

// 密钥思考兼容策略的跨层传递：400 修复链拿不到密钥，用 request-scoped
// 私有键携带（与 trimctx.go 同一范式），构造 payload 时剔除。
const thinkPolicyKey = "__app_think_policy"

// SetThinkPolicy 把本次请求的思考兼容策略写进 body（由准备阶段调用）
func SetThinkPolicy(body map[string]any, policy CompatPolicy) {
	if body == nil || policy == "" {
		return
	}
	body[thinkPolicyKey] = string(policy)
}

// ThinkPolicyFor 读取本次请求的思考兼容策略
//
// 没有注入时返回 convert_only（缺省策略，与 ParseKeyCompat 一致）：
// 探测等无用户上下文的路径按「允许换算」处理，宁可让请求跑通。
func ThinkPolicyFor(body map[string]any) CompatPolicy {
	if body != nil {
		if s, ok := body[thinkPolicyKey].(string); ok && s != "" {
			return CompatPolicy(s)
		}
	}
	return CompatConvertOnly
}

// StripThinkPolicy 从 body 删除私有键（发上游前调用，防止泄漏）
func StripThinkPolicy(body map[string]any) {
	if body != nil {
		delete(body, thinkPolicyKey)
	}
}
