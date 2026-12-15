// 数据面请求的上游预处理：协议校验 → 参数分级拒绝 → 思考语义翻译 → 上下文预算。
//
// 从 chat.go 的 handleChat 抽出（原函数 397 行，超 50 行硬上限）。
// 这一阶段的共同点：**宁可明确 400 也不要静默改语义**——
// 客户端以为自己关掉了思考、实际拿到思考结果，比直接报错更难排查。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// chatPrepare 预处理请求体，返回 (上游请求体, 诊断袋, 质量元信息, 是否继续)
//
// 返回 false 表示已写出错误响应，调用方应立即 return。
func (s *Server) chatPrepare(w http.ResponseWriter, r *http.Request, body map[string]any, src map[string]any, model string, c *app.Client, isResponses bool) (map[string]any, *app.QualityBag, qualityMeta, bool) {
	// 诊断袋：一次请求一个实例（不用包级变量，Go handler 是并发的）
	bag := s.App.NewQualityBag()

	// 模块 C + D：协议结构校验与参数分级拒绝
	if !s.chatValidateRequest(w, body, src, model, bag) {
		return nil, nil, qualityMeta{}, false
	}

	// 请求预处理（思考语义翻译、tools 归一化、参数收敛、thinking 注入）
	//
	// 返回的 Reject 非空表示「客户端思考意图与该渠道能力无法调和」，
	// 必须明确 400：宁可让客户端知道关不掉思考，也不要它以为自己关了、
	// 实际拿到思考结果（详见 thinking_intent.go）。
	upBody, thinkReject := s.App.PrepareUpstreamRequestEx(body, src, model, c)
	if thinkReject != "" {
		clientAPIError(w, thinkReject, 400, "thinking_not_supported")
		return nil, nil, qualityMeta{}, false
	}

	// 输出上限封顶：必须在上下文预算之前（预算用 max_tokens 预留输出）；
	// 客户端要得超过上游能力时截到上限，探测不到走 maxoutput_clamp.go 的兜底。
	if limit, from := s.App.ClampMaxOutput(upBody, src, model); limit > 0 {
		bag.Set(map[string]any{"max_output_clamped": limit, "max_output_source": from})
	}

	// 裁剪前字符数：裁剪后只剩发出去的部分，日志里要能同时看到「裁前 → 裁后」
	promptChars := sentChars(upBody)

	// 上下文预算（模块 A）
	var trimApplied bool
	var trimmedCount int
	var budgetOK bool
	upBody, trimApplied, trimmedCount, budgetOK = s.chatApplyContextBudget(w, upBody, src, model, c)
	if !budgetOK {
		return nil, nil, qualityMeta{}, false
	}

	// 诊断袋与质量元信息
	s.chatFillDiagnostics(bag, body, upBody, src, model, c, isResponses)
	qmeta := buildQualityMeta(upBody, promptChars, trimApplied, trimmedCount)
	return upBody, bag, qmeta, true
}

// chatFillDiagnostics 写入诊断袋：参数档案、换源漂移、协议出入
func (s *Server) chatFillDiagnostics(bag *app.QualityBag, body, upBody map[string]any, src map[string]any, model string, c *app.Client, isResponses bool) {
	// 模块 D：参数档案（只记录被改了哪些参数，便于事后回答「这次请求到底动了什么」）
	bag.Set(map[string]any{
		"parameter_profile": app.ParamProfile(upBody, s.App.EffectiveThinkingMode(src, model)),
	})

	// 模块 B：换源漂移检测（此刻不写 upstream_model，最终上游名按实际成功的源回填）。
	s.App.ModelIdentityDriftCheck(bag, strOf(body, "model"), c.KeyID, intOfAny(src, "id"))

	// 协议入/出（写日志用：客户端协议 vs 实际发往上游的协议）
	protoIn := "chat"
	if isResponses {
		protoIn = "responses"
	}
	bag.Set(map[string]any{
		"protocol_in":  protoIn,
		"protocol_out": strings.ToLower(strOf(src, "protocol")),
	})
}

// buildQualityMeta 组装质量诊断元信息（裁剪前后都要记，后台日志页据此判断请求规模）
func buildQualityMeta(upBody map[string]any, promptChars int, trimApplied bool, trimmedCount int) qualityMeta {
	q := qualityMeta{
		MessagesCount:   countMessages(upBody["messages"]),
		PromptChars:     promptChars,
		PromptCharsSent: sentChars(upBody),
		TrimApplied:     0,
		TrimmedMsgCount: 0,
		ToolsCount:      countTools(upBody["tools"]),
	}
	if trimApplied {
		q.TrimApplied = 1
		q.TrimmedMsgCount = trimmedCount
	}
	return q
}

// chatValidateRequest 协议结构校验（模块 C）与参数分级拒绝（模块 D）
//
// 两者都是「只读判定、失败即拒」的纯校验，合并成一个函数便于与 PHP 对照。
func (s *Server) chatValidateRequest(w http.ResponseWriter, body map[string]any, src map[string]any, model string, bag *app.QualityBag) bool {
	// 模块 C：协议结构校验（只读，不修改请求）
	// 必须在协议归一之后、发给上游之前——此时 messages 已是 chat 形状。
	// original 传 nil 表示本就是 chat 协议，无可对比对象（responses/anthropic 已在上面转换）。
	protocolRules := s.App.ProtocolValidate(body, nil)
	if len(protocolRules) > 0 {
		bag.Set(map[string]any{"protocol_findings": app.FormatProtocolFindings(protocolRules)})
		// 开关置 1 时，非法 tool 配对升级为 400（客户端能自己修）
		if reject := s.App.ProtocolEnforceReject(protocolRules, body["messages"].([]any)); reject != "" {
			clientAPIError(w, reject, 400, "invalid_tool_call_structure")
			return false
		}
	}
	// 模块 D：P3 参数分级拒绝（开关关闭时恒放行）
	if reason := s.App.ParamGuardRejectReason(body, src, model); reason != "" {
		clientAPIError(w, reason, 400, "unsupported_parameter")
		return false
	}
	// 采样参数范围校验（2026-12-09 审查 2.4）：temperature 0~2、top_p 0~1，
	// 非数字类型直接拒。此前这两个值全仓只搬运不校验，非法值全靠上游 400 兜底，
	// 客户端看到的是「上游报错」而不是「你哪个参数传错了」。
	// 与 /v1/messages 共用 app.ValidateSamplingParams，两条入口同一口径。
	if reason := app.ValidateSamplingParams(body); reason != "" {
		clientAPIError(w, reason, 400, "invalid_sampling_parameter")
		return false
	}
	return true
}

// chatApplyContextBudget 上下文预算（超限处置只看 settings.context_trim_accept；system 超预算必 400）。
func (s *Server) chatApplyContextBudget(w http.ResponseWriter, upBody map[string]any, src map[string]any, model string, c *app.Client) (map[string]any, bool, int, bool) {
	out, trimmed, count, reject := s.applyContextBudget(upBody, src, model, c)
	if reject != "" {
		clientAPIError(w, reject, 400, "context_budget_exceeded")
		return nil, false, 0, false
	}
	return out, trimmed, count, true
}

// applyContextBudget 上下文预算计算（chat 与 anthropic 共用；只返回拒绝文案，错误形状由调用方决定）。
func (s *Server) applyContextBudget(upBody map[string]any, src map[string]any, model string, c *app.Client) (map[string]any, bool, int, string) {
	var key map[string]any
	if c != nil {
		key = c.Key
	}
	// 付费闸门（2026-12-11）：免费 256K / 付费 500K（可调至 1M）。
	// 放在 CtxApply 之前：它比模型窗口更严时先按它拒，这样免费用户
	// 拿到的是「为什么被限、怎么解锁」，而不是一句上游的超限报错。
	gate := s.App.CtxGateForClient(c)
	if rej := s.App.CtxGateReject(upBody, gate); rej != "" {
		return nil, false, 0, rej
	}
	ctxRes := s.App.CtxApply(upBody, src, model, key)
	if ctxRes.Reject != "" {
		return nil, false, 0, ctxRes.Reject
	}
	// 把「本次是否允许裁剪」传下去：Trae 协议有自己的字符预算裁剪
	// （api_sources.context_budget_chars，默认 18000 字符），它拿不到密钥，
	// 只能靠这个私有键与主链路保持同一口径，否则会出现
	// 「主链路不裁、Trae 照裁」的不一致。发上游前由 StripTrimCtx 剔除。
	app.SetTrimCtx(ctxRes.Body, s.App.CtxTrimAllowed(key))
	return ctxRes.Body, ctxRes.TrimApplied, ctxRes.TrimmedCount, ""
}
