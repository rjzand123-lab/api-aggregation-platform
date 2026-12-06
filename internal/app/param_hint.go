// 上游拒绝后给调用方的「怎么做」指引
//
// 为什么单独成文件：failover.go 已超 1000 行，而这段逻辑是纯文案生成，
// 与「换源重试」的调度职责无关。本项目约定单文件 <200 行。
//
// 设计原则（用户明确要求，2026-11-23）：
// **原样回传上游报错时必须带上「你该怎么做」**，不能只丢一句
// 「参数不被接受」让客户端瞎试。指引要具体到「去哪、点哪个开关」。
package app

import "strings"

// paramHintFor 按上游 400 的具体原因，生成可操作的指引
//
// 返回的文案直接拼进客户端可见的错误消息里，因此：
//   - 不出现源名/id/密钥（泄露渠道商与账号）
//   - 只说客户端自己请求的模型别名
//   - 必须点名「后台哪里改」，否则用户不知道下一步
func (a *App) paramHintFor(fail *AttemptResult) string {
	if fail == nil || len(fail.Body) == 0 {
		return ""
	}
	raw := string(fail.Body)

	// ① 上游「渠道校验」拒绝（WorkBuddy 系 400/11-128）
	//
	// 这类拒绝和参数结构、账号、额度、网络全都无关：上游拿 system/assistant
	// 的提示词做子串匹配。网关已在转发前改写已知指纹（见 workbuddy_gatephrase.go），
	// 走到这里说明是未登记的新词条，只能由管理员补规则——绝不能让调用方去
	// 「检查 messages/tools」，那方向是错的。
	if isChannelGateBody(raw) {
		return "该请求被上游渠道校验拦截（与参数结构、账号、额度、网络均无关），" +
			"请联系管理员补充提示词指纹改写规则。"
	}

	// ② 上游明确说「某个思考字段不支持，请改用另一个」
	//
	// 实测原文（AMD 源 deepseek-flash）：
	//   "thinking" is not supported on /v1/chat/completions and was not
	//   applied. Use "reasoning_effort" (or "reasoning.effort") to control
	//   thinking.
	//
	// 这是最能给出精确指引的情形：连目标字段名都在报错里，直接告诉用户
	// 「换成哪个字段」即可，他可能改完立刻就能用。
	if f := suggestFormFromError(raw); f != "" {
		// 被拒的是「客户端原本用的字段」，建议的是「上游点名的字段」。
		// 上游原文已点名目标字段时，客户端照着改就能立即用，这是最精确的指引。
		return "该渠道不支持当前的思考控制写法，请改用「" + formFieldName(f) + "」；" +
			"若你的客户端无法改字段，请让管理员在后台「密钥管理 → 字段兼容」里" +
			"把策略设为「转换 + 保底」——网关会自动转换或舍弃该参数，" +
			"保证请求一定能跑通。"
	}

	// ③ 上游说「不能关闭思考」
	if ThinkingDisableRejected(fail.Body) {
		return "该渠道无法关闭思考，客户端要求「不思考」的写法无法被满足。" +
			"请改用支持关闭思考的模型；或让管理员在后台「密钥管理 → 字段兼容」里" +
			"把策略设为「转换 + 保底」，网关会丢弃该参数以保证请求可用。"
	}

	// ④ 上游点名了某个不认识的参数（取不到具体字段名时给通用指引）
	if up := unsupportedParamName(raw); up != "" {
		return "该渠道不支持参数「" + up + "」，请移除它后重试；" +
			"或让管理员在后台「密钥管理 → 字段兼容」里把策略设为「转换 + 保底」，" +
			"网关会自动丢弃无法表达的参数以保证请求可用。"
	}
	return ""
}

// isChannelGateBody 上游是否按「渠道校验」拒绝（WorkBuddy 系 400/11-128）
//
// 判据**两半都要**：业务码 11-128 之外还得有那句 msg 措辞。
// 同一个业务码还被另外两道门使用（缺会话 id、首条不是 system），只认 code
// 会把它们也认成渠道校验 —— 那比通用文案更误导，因为该改的地方完全不同。
//
// 上游这份 body 不是合法 JSON（"code":11-128 未加引号），所以只能做文本匹配。
func isChannelGateBody(body string) bool {
	if body == "" {
		return false
	}
	low := strings.ToLower(body)
	if !strings.Contains(low, "11-128") {
		return false
	}
	return strings.Contains(low, "unapproved channel") || strings.Contains(low, "illegal api invocation")
}

// formFieldName 形态 → 该形态对应的字段名（给用户看的）
func formFieldName(f thinkFieldForm) string {
	switch f {
	case FormThinkingObject:
		return "thinking"
	case FormReasoningEffort:
		return "reasoning_effort"
	case FormEnableThinking:
		return "enable_thinking"
	}
	return "该参数"
}

// unsupportedParamName 从上游错误体里提取它点名的参数名
//
// 各家写法差异极大，只覆盖最常见、且有明确字段名的几种：
//
//	{"error":{"param":"thinking"}}                     OpenAI 系
//	"unsupported parameter: thinking"                  纯文本
//	"Unknown parameter 'thinking'"                     部分中转
//
// 返回空串表示认不出，调用方退回通用指引。
func unsupportedParamName(body string) string {
	if strings.TrimSpace(body) == "" {
		return ""
	}
	low := strings.ToLower(strings.ReplaceAll(body, `\"`, `"`))

	// 形如 "param":"thinking" / "param": "thinking"
	if i := strings.Index(low, `"param"`); i >= 0 {
		if name := quotedValueAfter(low[i:]); name != "" {
			return name
		}
	}
	// 形如 unsupported parameter: thinking
	for _, kw := range []string{"unsupported parameter:", "unsupported parameter ", "unknown parameter:", "unknown parameter "} {
		if i := strings.Index(low, kw); i >= 0 {
			if name := firstIdent(low[i+len(kw):]); name != "" {
				return name
			}
		}
	}
	return ""
}

// quotedValueAfter 取这段文本里第一个 「: "值"」形态的值
func quotedValueAfter(s string) string {
	colon := strings.Index(s, ":")
	if colon < 0 {
		return ""
	}
	rest := s[colon+1:]
	start := strings.Index(rest, `"`)
	if start < 0 {
		return ""
	}
	rest = rest[start+1:]
	end := strings.Index(rest, `"`)
	if end <= 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}

// firstIdent 取开头那段标识符（字母/数字/下划线/点/连字符）
func firstIdent(s string) string {
	s = strings.TrimLeft(s, " \t\r\n\"'")
	out := make([]rune, 0, 24)
	for _, r := range s {
		ok := r == '_' || r == '.' || r == '-' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !ok {
			break
		}
		out = append(out, r)
		if len(out) >= 40 {
			break
		}
	}
	return string(out)
}
