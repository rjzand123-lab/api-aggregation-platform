// 本文件由 chat.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"encoding/json"
	"net/http"
	"strings"
)

// anthropicWriteSuccess 成功路径输出（流式转发 / 非流式协议转换）
func (s *Server) anthropicWriteSuccess(w http.ResponseWriter, res *app.FailoverResult, at *app.AttemptResult, model string, c *app.Client, stream bool) {
	if stream && at.StreamBody != nil {
		// 计费在 anthropicStream 内部收尾：usage 只有读完流才知道
		s.anthropicStream(w, res, at, model, c)
		return
	}
	// 非流式：chat → anthropic 形状
	var up map[string]any
	var usage app.Usage
	if err := json.Unmarshal(at.Body, &up); err == nil {
		// usage 必须从**上游 chat 响应体**取，而不是从转换后的 Anthropic 体：
		// 转换会把 prompt_tokens 改名成 input_tokens 且缓存字段可能被丢掉，
		// 用转换后的体重算会与 chat 端点算出两个不同的数。
		usage = app.ExtractUsageTokens(up["usage"])
		out, _ := json.Marshal(app.ChatToAnthropicResponse(up))
		WriteJSONRaw(w, http.StatusOK, out)
	} else {
		// 上游返回的不是 JSON：原样透传（与 chat 端点同口径），
		// 此时解析不出 usage，按零用量记账——不是「不计费」，只是这次没有量。
		WriteJSONRaw(w, at.HTTP, at.Body)
	}
	// 响应已发出后才计费：扣费失败/写日志失败都不能再影响客户端
	anthropicBill(s, res, at, model, false, usage)
}

// anthropicFailLog 失败时写日志
//
// 对外只给脱敏文案，内部诊断（含源名/密钥/上游真名）只落日志——
// 这里原先直接把 res.Result.Error 返回给 Anthropic 客户端，属于信息泄露。
func (s *Server) anthropicFailLog(res *app.FailoverResult, c *app.Client, model string, stream bool) {
	at := res.Result
	if at == nil || at.Error == "" {
		return
	}
	code := 502
	if at.HTTP >= 400 {
		code = at.HTTP
	}
	s.logFailure(res, c, model, stream, code, at.Error, at.Body, qualityMeta{})
}

// anthropicQuotaGate 客户端日限额 + 余额门
//
// 与 handleChat 口径一致：此前 Anthropic 端点漏了日限额这一步，
// 同一把密钥走 /v1/messages 可以绕过 daily_limit，而 /v1/chat/completions 会拦。
//
// 返回 false 表示已写出错误响应。
func (s *Server) anthropicQuotaGate(w http.ResponseWriter, r *http.Request, c *app.Client) bool {
	// 每分钟限速：与 chat 路径同一套口径（账号 + IP 双维度）
	if sec := s.App.RPMExceeded(c, app.ResolveClientIP(r.Header, r.RemoteAddr, s.App, nil)); sec > 0 {
		anthropicAPIError(w, 429, rpmRejectMessage(s.App, c, sec), "rpm_limit_exceeded")
		return false
	}
	daily := intOfMap(c.Key, "daily_limit")
	if daily > 0 && s.App.ClientUsedToday(c.KeyID) >= daily {
		anthropicAPIError(w, 429, "已达今日请求上限，请明天再来或联系管理员提高上限", "rate_limit_exceeded")
		return false
	}
	if daily > 0 {
		s.App.RateHit("client:"+app.Itoa(c.KeyID), s.App.Now().Format("2006-01-02"))
	}
	if gate := s.App.BillingGate(c); gate != nil {
		anthropicAPIError(w, gate.Code, gate.Message, gate.Type)
		return false
	}
	return true
}

// anthropicSelectSource 选源并把实际模型名写回请求体
//
// 返回 (源, 模型名, 是否继续)。返回 false 表示已写出错误响应。
func (s *Server) anthropicSelectSource(w http.ResponseWriter, chatBody map[string]any, bare string, c *app.Client) (map[string]any, string, bool) {
	ctx := app.SelectCtx{
		KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.EffectiveTierMask,
		RelayAllowed: c.RelayAllowed, ExtraTierMask: c.ExtraOnlyTierMask(),
	}
	if bare == "" || strings.EqualFold(bare, "auto") {
		picked, m := s.App.PickRandomSource(ctx)
		if picked == nil {
			anthropicAPIError(w, 503, "没有可用的 API 源（可能全部禁用或已限流），请稍后重试", "no_source_available")
			return nil, "", false
		}
		chatBody["model"] = m
		return picked, m, true
	}
	picked := s.App.PickSource(bare, ctx)
	if picked == nil {
		anthropicAPIError(w, 503, "模型 \""+bare+"\" 没有可用的 API 源（不存在、已禁用或已限流），请核对模型名或稍后重试", "no_source_available")
		return nil, "", false
	}
	chatBody["model"] = bare
	return picked, bare, true
}

// anthropicPrepare 协议结构校验 → 参数分级拒绝 → 思考语义翻译
//
// 三步的顺序与 chat 端点完全一致（见 chat_prepare.go），错误形状换成
// Anthropic 的。返回 false 表示已写出错误响应。
func (s *Server) anthropicPrepare(w http.ResponseWriter, chatBody map[string]any, src map[string]any, model string, c *app.Client) (map[string]any, bool) {
	// 模块 C：协议结构校验
	if rules := s.App.ProtocolValidate(chatBody, nil); len(rules) > 0 {
		if reject := s.App.ProtocolEnforceReject(rules, chatBody["messages"].([]any)); reject != "" {
			anthropicAPIError(w, 400, reject, "invalid_tool_call_structure")
			return nil, false
		}
	}
	// 模块 D：P3 参数分级拒绝
	if reason := s.App.ParamGuardRejectReason(chatBody, src, model); reason != "" {
		anthropicAPIError(w, 400, reason, "unsupported_parameter")
		return nil, false
	}
	// 采样参数范围校验（2026-12-09 审查 2.4）：与 chat 端点共用同一个校验函数。
	// AnthropicToChat 会把 temperature/top_p 原样搬进 chatBody，所以这里校验
	// 的就是客户端原始值；不校验的话换到 /v1/messages 就能把非法值透传给上游。
	if reason := app.ValidateSamplingParams(chatBody); reason != "" {
		anthropicAPIError(w, 400, reason, "invalid_sampling_parameter")
		return nil, false
	}
	upBody, thinkReject := s.App.PrepareUpstreamRequestEx(chatBody, src, model, c)
	if thinkReject != "" {
		// type 与 chat 端点对齐为 thinking_not_supported：此前这里用
		// invalid_request_error，同一语义在两条端点上报不同 type，
		// 客户端按 type 分支时行为不一致。
		anthropicAPIError(w, 400, thinkReject, "thinking_not_supported")
		return nil, false
	}

	// 输出上限封顶 + 上下文预算（2026-12-09 审查 2.5）
	//
	// 这两步原先只在 chat 路径有（见 chat_prepare.go:48、:56），anthropic 路径
	// 完全没有：同一把密钥换到 /v1/messages，超长上下文与超大 max_tokens 就不受
	// 同一道闸门约束。顺序与 chat 端点严格一致，理由也一样——预算计算会用
	// max_tokens 预留输出空间（见 CtxBudgetFor 的 reserve），先封顶预算才算得对。
	//
	// 这里不写诊断袋（bag 只属于 chat 路径），所以丢弃 ClampMaxOutput 的来源标记。
	s.App.ClampMaxOutput(upBody, src, model)
	budgeted, _, _, ctxReject := s.applyContextBudget(upBody, src, model, c)
	if ctxReject != "" {
		anthropicAPIError(w, 400, ctxReject, "context_budget_exceeded")
		return nil, false
	}
	return budgeted, true
}

// handleAnthropicMessages /v1/messages（Anthropic 客户端协议）
func (s *Server) handleAnthropicMessages(w http.ResponseWriter, r *http.Request, c *app.Client) {
	body, err := decodeJSONBody(r)
	if err != nil {
		anthropicAPIError(w, 400, "请求体必须是合法的 JSON", "invalid_request_error")
		return
	}

	// 会话身份必须在**协议转换之前**用原始 Anthropic body 算（2026-12-09）。
	//
	// 为什么不能放在 AnthropicToChat 之后：转换器是白名单重建
	// （anthropic_to_chat.go），只搬 model/stream/max_tokens/temperature/
	// top_p/stop/tools/tool_choice/thinking/messages。原始 body 里的
	// conversation_id / session_id / chat_id 会在转换后**丢失**，
	// 只剩请求头还能参与身份计算。
	//
	// 同时这也修掉了「先选源、后算身份」的顺序问题（设计 §1.4）：
	// 原来 anthropicSelectSource 在 :180 就选完源了，绑定优先根本来不及生效。
	sess := app.SessionIdentityOf(sessionHeaders(r), body)

	// Anthropic 请求 → chat 形状（内部统一按 chat 处理）
	chatBody := AnthropicToChat(body)

	if !s.anthropicQuotaGate(w, r, c) {
		return
	}

	stream := false
	if v, ok := chatBody["stream"].(bool); ok {
		stream = v
	}

	rawModel, _ := chatBody["model"].(string)
	bare, tier := s.App.SplitModelPrefix(rawModel)
	isAuto := bare == "" || strings.EqualFold(bare, "auto")

	src, model, ok := s.anthropicSelectSourceWithBound(w, r, chatBody, bare, tier, c, sess)
	if !ok {
		return
	}
	// 响应侧没有协议转换的渠道（当前只有 kiro）直接拒绝：与 chat 端点同口径。
	// 选源阶段已跳过这类源，这里兜「会话绑定命中」这类绕过排序的路径。
	if app.ResponseSideUnsupported(strOf(src, "protocol")) {
		anthropicAPIError(w, http.StatusNotImplemented,
			app.ResponseSideUnsupportedMessage(strOf(src, "protocol")), "channel_protocol_unsupported")
		return
	}

	// dsh 会话头强制（2026-12-10）—— 与 /v1/chat/completions 同一条闸门。
	//
	// 三条数据面入口各自独立选源，只挂一条的话换个端点就能绕过。
	// 判据用**客户端原始请求**的 UA 与会话头；dsh 走 /v1/messages 时 UA 不变。
	if s.dshSessionRequired(w, r, src, c, false) {
		return
	}

	// 内容安全检测（2026-12-08）—— 与 /v1/chat/completions 同一条闸门。
	//
	// **必须在这个端点上也挂**：三条数据面入口（chat / responses / messages）
	// 走的是各自独立的选源与预处理函数，只挂一条的话，换个端点就能绕过检测。
	// 用 chatBody（协议转换后）而不是原始 body：ModerationInputs 认的是
	// messages 结构，Anthropic 的 content 分块在转换后才是统一形状。
	//
	// 会话身份已在函数开头用**原始 body** 算好（sess），这里直接复用：
	// 绝不能用 upBody 重算（它可能已被上下文裁剪，指纹会漂移）。
	if s.moderationCheck(w, r, chatBody, src, c, tierOfSrc(src), sess.Fingerprint) {
		return
	}

	upBody, ok := s.anthropicPrepare(w, chatBody, src, model, c)
	if !ok {
		return
	}
	res := s.App.ProxyWithFailover(r.Context(), src, upBody, stream, model, c, tier, isAuto, sess)
	if res.Result != nil && res.Result.RiskBlocked {
		s.handleFinalRiskBlock(w, r, c, res.Source, model, tierOfSrc(src), res.Result, true)
		return
	}
	if res.Result == nil || !res.Result.OK {
		s.anthropicFailLog(res, c, model, stream)
		anthropicFail(w, res, model, stream, c)
		return
	}
	s.anthropicWriteSuccess(w, res, res.Result, model, c, stream)
}
