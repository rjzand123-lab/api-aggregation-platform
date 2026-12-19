// 数据面 /v1/chat/completions、/v1/responses、/v1/messages 的完整处理。
// 流程：鉴权 → 读体 → 日限额 → 余额门 → 协议转换 → 选源 → 预处理 → 故障切换 → 输出 → 日志/计费。
// 各阶段拆在同目录：chat_preflight.go / chat_select.go / chat_prepare.go / chat_write.go。
package httpsrv

import (
	"aiapigo/internal/app"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// handleChat /v1/chat/completions 与 /v1/responses
func (s *Server) handleChat(w http.ResponseWriter, r *http.Request, c *app.Client, isResponses bool) {
	// 1) 前置校验
	body, ok := s.chatPreflight(w, r, c, isResponses)
	if !ok {
		return
	}

	stream := false
	if v, ok := body["stream"].(bool); ok {
		stream = v
	}

	// 1.5) 不可变原始请求快照：必须在选源前（选源会改写 body["model"]），
	// 使切源能从原始请求重建（见 app/attempt_build.go 与 failover_raw.go）。
	clientModel, _ := body["model"].(string)
	raw := app.NewRawRequest(body, clientModel, stream, isResponses)

	// 1.8) 占位日志行（2026-12-16）：请求一进来就落一行 status=2「进行中」，
// 详细决策记录已移入知识库与提交说明。
	pendingLogID := s.App.BeginPendingLog(app.LogParams{
		Client: c,
		Model:  clientModel,
		Stream: stream,
	}, time.Now())
	r = r.WithContext(app.WithPendingLogID(r.Context(), pendingLogID))
	// 提前拒绝的出口必须收尾占位行（见 AbandonPendingLog）：这些分支不写
	// request_logs（没有上游用量），不标记就永远停在「进行中」。
	// 已正常回填的行 status 已是 0/1，这里的条件 UPDATE 不会覆盖真实结果。
	abandoned := false
	defer func() {
		if !abandoned && pendingLogID > 0 {
			s.App.AbandonPendingLog(pendingLogID, "请求在上游之前结束（未产生用量）")
		}
	}()
	// finishPending 显式收尾（带具体原因），让用户知道为什么这条没有用量；
	// 不调它就由上面的 defer 用通用原因收尾，绝不会漏成「永远进行中」。
	finishPending := func(msg string) {
		s.App.AbandonPendingLog(pendingLogID, msg)
	}

	// 2) 选源（同时得到会话身份，转发层复用同一个值，不重算）
	src, model, sess, ok := s.chatSelectSource(w, r, body, c)
	if !ok {
		finishPending("选源失败：模型没有可用的 API 源（不存在/已禁用/已限流）")
		return
	}
	// 响应侧没有协议转换的渠道（当前只有 kiro）直接拒绝，不进入转发。
	//
	// 选源阶段（app.SourceCandidates）已经跳过这类源，这里兜的是
	// 「会话绑定命中」等绕过排序的路径：宁可给一条明确的 501，
	// 也不让用户拿到 200 + 空流这种伪成功（审查 06 🔴4）。
	if app.ResponseSideUnsupported(strOf(src, "protocol")) {
		finishPending("渠道不支持响应侧协议转换（未发送上游）")
		clientAPIError(w, app.ResponseSideUnsupportedMessage(strOf(src, "protocol")),
			http.StatusNotImplemented, "channel_protocol_unsupported")
		return
	}
	rawModel, _ := body["model"].(string)
	bare, tier := s.App.SplitModelPrefix(rawModel)
	isAuto := bare == "" || strings.EqualFold(bare, "auto")

	// 2.5) 内容安全检测：选源后、预处理前（范围可细化到源/档位/账号，
	// 且留证要的是用户原始内容，见 app.ModerationInScope）。命中回 403 并落盘封禁。
	if s.moderationCheck(w, r, body, src, c, tierOfSrc(src), sess.Fingerprint) {
		finishPending("内容安全检测拦截（未发送上游）")
		return
	}

	// 2.6) dsh 会话头强制：选源后、预处理前，只看原始请求 UA 与会话头。
	// 不带会话头时长对话指纹漂移、账号来回跳，是最明显的风控特征，故默认拒绝。
	if s.dshSessionRequired(w, r, src, c, true) {
		finishPending("缺少会话标识，按规则拒绝（未发送上游）")
		return
	}

	// 3) 预处理（协议校验 / 参数拒绝 / 思考翻译 / 上下文预算）
	upBody, bag, qmeta, ok := s.chatPrepare(w, r, body, src, model, c, isResponses)
	if !ok {
		finishPending("请求预处理未通过（协议/参数/上下文预算，未发送上游）")
		return
	}

	// 4) 故障切换转发（传原始快照，使切源能从原始请求重建）
	//
	// 同时挂上尝试计数器：每次真正发上游就 +1，并实时写进诊断袋。
	// 改造前 attempt_count 恒为 0（QualityBag.Attempt 从未被调用），
	// 生产 7 天 2306 条记录全部为 0，导致「切源发生了几次」无法回答。
	counter := app.NewAttemptCounter(func(total int) {
		bag.Set(map[string]any{"attempt_count": total})
	})
	r = r.WithContext(app.WithAttemptCounter(r.Context(), counter))
	// 等待期保活：上游长 prompt 可能要 30 秒以上才回响应头，等待期间
	// 客户端一个字节都收不到就会自己断开（nginx 499 / 网关 502）。
	// 必须包在转发之前——卡住的时间正是在转发里等上游响应头。
	if stream {
		if flusher, ok := w.(http.Flusher); ok {
			pre := newStreamPrelude(w, flusher)
			defer pre.Close()
			w = pre
		}
	}
	res := s.chatForward(w, r, raw, src, upBody, stream, model, c, tier, isAuto, bag, sess)

	// 5) 输出
	if res.Result == nil {
		if !writePreludeStreamError(w, isResponses, false, "上游请求失败（无可用密钥）", "upstream_error", 502) {
			clientAPIError(w, "上游请求失败（无可用密钥）", 502, "upstream_error")
		}
		return
	}
	at := res.Result

	if !at.OK {
		if s.handleFinalRiskBlock(w, r, c, res.Source, model, tierOfSrc(src), at, false, isResponses) {
			// 内容拦截是本地结论，不产生上游用量、也不写 request_logs：
			// 占位行交给上面的 defer 收尾。
			return
		}
		// 以下两条路径都会经 LogRequest 回填占位行（PendingID），不再走兜底。
		abandoned = true
		s.chatWriteFailure(w, r, res, at, c, model, stream, isResponses, bag, qmeta)
		return
	}
	// 成功输出同样在内部完成回填
	abandoned = true
	if stream {
		s.chatWriteStream(w, r, res, at, model, c, isResponses, bag, qmeta, upBody)
		return
	}
	s.chatWriteOnce(w, r, res, at, model, isResponses, bag, qmeta, upBody)
}

// chatForward 执行故障切换转发，并按最终成功的源补上游真实模型名
func (s *Server) chatForward(w http.ResponseWriter, r *http.Request, raw *app.RawRequest, src, upBody map[string]any, stream bool, model string, c *app.Client, tier *int, isAuto bool, bag *app.QualityBag, sess app.SessionIdentity) *app.FailoverResult {
	// 会话粘性 / 密钥独占：sess 由选源阶段用客户端原始请求算出，这里原样传给转发层，
	// 不能用裁剪后的 upBody 重算（指纹会漂移，见 app/failover_bindctx.go）。
	// 额度状态提示走 X- 前缀响应头（不改 body），且必须在转发前写。
	s.annotateExtraGrant(w, c, src)

	// 会话头观测（调试开启时才写）：把「客户端到底发了哪些会话头」
	// 留成证据，避免「以为框架会发、其实没发」导致子代理每轮随机换账号。
	// 只在粘性/独占对该源生效时观测——关着的源这条日志毫无意义。
	if s.App.SessionAffinityEnabled(src) || s.App.KeyExclusiveEnabled(src) {
		// 观测也用 sess.Fingerprint（与绑定读写同一个值），
		// 否则日志里看到的指纹和实际用的绑定键对不上，排查时会误判。
		s.observeSessionHeaders(sessionHeaders(r), sess.Fingerprint, intOfAny(src, "id"))
	}

	res := s.App.ProxyWithFailoverRaw(r.Context(), raw, src, upBody, stream, model, c, tier, isAuto, sess)

	// 模块 B/F：按**最终成功的源**补上游真实模型名。
	// 必须在这里算：别名需要在「这个源」的上下文里才能换成真名，
	// 而故障切换后最终源可能已不是初始 src——用初始 src 算会写出
	// 「source_id=A、upstream_model=B 的模型」这种互相矛盾的日志。
	if up := app.UpstreamModelName(res.Source, model); up != "" {
		bag.Set(map[string]any{"upstream_model": app.TruncRunesEllipsis(up, 100)})
	}
	return res
}

// ---- 合并自 chat_part2.go ----

// 本文件由 chat.go 按职责拆分而来（原文件超 200 行硬上限）。
// 豁免：226 行（200 目标线之上，240 死线之下）。原因：resultOf / classifyErrorSource / ipInfoOf / logFailure / errorBodyOf / finishLog 是同一次请求写同一条 request_logs 记录的分步实现（取结果→判来源→写行→取错误体→收尾），拆开要把 res/at/q 三个中间结构一路传参。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。

// ipInfoOf 从故障转移结果里取请求来源 IP 快照（取不到时返回零值）
// 详细决策记录已移入知识库与提交说明。
func pendingLogIDOf(res *app.FailoverResult) int64 {
	if res == nil {
		return 0
	}
	return res.PendingLogID
}

func ipInfoOf(res *app.FailoverResult) app.IPInfo {
	if res == nil {
		return app.IPInfo{}
	}
	return res.IPInfo
}

// logFailure 记录失败请求（失败也必须落日志，否则限流/无源在日志里完全不可见）。
// classifyErrorSource 判错误来源层：at.HTTP==0 → network，>=400 或上游错误信封 → upstream，否则 platform。
// resultOf 安全取出 res 里的上游尝试结果（res 可能为 nil）。
func resultOf(res *app.FailoverResult) *app.AttemptResult {
	if res == nil {
		return nil
	}
	return res.Result
}

func classifyErrorSource(at *app.AttemptResult, code int) string {
	if at == nil {
		// 没有尝试记录：选源阶段就失败了（无可用源/全部冷却）→ 本站产生
		return app.ErrSourcePlatform
	}
	if at.HTTP == 0 {
		// 上游没给状态码：连接失败、超时，或客户端主动断开
		return app.ErrSourceNetwork
	}
	if at.HTTP >= 400 {
		// 上游确实返回了错误码，我们透传 → 上游来源
		return app.ErrSourceUpstream
	}
	// 上游 2xx 但报错（业务错误信封 / 流内错误帧）：错误是上游给的，
	// 不是本站拒绝。判成 platform 会让后台「失败来源」统计把上游问题
	// 记到本站头上，排查时先查自己的配置，方向就错了。
	if at.UpstreamCodeNorm != "" || at.UpstreamCode != "" {
		return app.ErrSourceUpstream
	}
	// 上游成功但后续环节失败（如流式解析），归为本站
	_ = code
	return app.ErrSourcePlatform
}

func (s *Server) logFailure(res *app.FailoverResult, client *app.Client, model string, stream bool, code int, errMsg string, errBody []byte, q qualityMeta) {
	if client == nil {
		return
	}
	var src, skeys map[string]any
	var reqPayload []byte
	if res != nil {
		src = res.Source
		skeys = res.SourceKey
		// 失败时保留实际发往上游的请求体：上游 400 只回一句
		// invalid_request，不说是哪个字段；没有原始 body 就只能靠猜。
		// 之前这里没传，导致 payload_log 打开后 request_body 仍为 null。
		if res.Result != nil {
			reqPayload = res.Result.Payload
		}
	}
	// 失败也要记真实耗时：此前 MS 写死 0，日志页全是「0ms」，
	// 看起来像「请求立刻失败」，掩盖了它其实是流末尾才出的事。
	recvAt := time.Now()
	if res != nil && !res.RecvAt.IsZero() {
		recvAt = res.RecvAt
	}
	ms := int(time.Since(recvAt).Milliseconds())
	if ms < 0 {
		ms = 0
	}
	p := app.LogParams{
		Client:    client,
		Source:    src,
		SourceKey: skeys,
		Model:     model,
		Stream:    stream,
		Success:   false,
		HTTP:      code,
		MS:        ms,
		TTFTMs:    -1,
		Chars:     q.PromptChars,
		Error:     errMsg,
		// 上游原始错误体必须落库：没有它，后台只能看到「（工具定义不被上游接受）」
		// 这种关键词猜测文案，永远不知道上游到底报了什么字段。
		Body:            reqPayload,
		ErrorBody:       errBody,
		RecvAt:          recvAt,
		SentAt:          recvAt,
		RespAt:          time.Now(),
		MessagesCount:   q.MessagesCount,
		PromptCharsSent: q.PromptCharsSent,
		TrimApplied:     q.TrimApplied,
		TrimmedMsgCount: q.TrimmedMsgCount,
		ToolsCount:      q.ToolsCount,
		ErrorSource:     classifyErrorSource(resultOf(res), code),
		IPInfo:          ipInfoOf(res),
		SessionFP:       res.SessionFP,
		SessionMsgCount: res.SessionMsgCount,
		PendingID:       pendingLogIDOf(res),
	}
	s.App.EnqueueBilling(func() { s.App.LogRequest(p) })
}

// qualityMeta 质量诊断元信息（随 finishLog 一起落库）
type qualityMeta struct {
	MessagesCount   int
	PromptChars     int // 裁剪前消息字符数（未裁剪时与 PromptCharsSent 相同）
	PromptCharsSent int
	TrimApplied     int
	TrimmedMsgCount int
	ToolsCount      int
	// Quality 诊断袋快照（模块 B/C/D/E）。nil 表示开关全关，相关列写 NULL。
	Quality map[string]any
}

// errorBodyOf 只在失败时返回上游错误体（成功返回 nil）；
// 旧实现把成功响应也写进 upstream_error，使「有值=上游报错」判读失效。
func errorBodyOf(success bool, at *app.AttemptResult) []byte {
	if success || at == nil {
		return nil
	}
	return at.Body
}

// finishLog 写请求日志并扣费（响应已发出，失败不影响客户端）
func (s *Server) finishLog(res *app.FailoverResult, at *app.AttemptResult, model string, success, stream bool, usage app.Usage, ttft int, q qualityMeta) {
	// response_ms 记录到完整流结束；at.Duration 只到响应头，不能代表回答耗时。
	ms := int(at.Duration.Milliseconds())
	if !at.SentAt.IsZero() {
		ms = int(time.Since(at.SentAt).Milliseconds())
	}
	p := app.LogParams{
		Client:    res.Client,
		Source:    res.Source,
		SourceKey: res.SourceKey,
		Model:     model,
		Stream:    stream,
		Success:   success,
		HTTP:      at.HTTP,
		MS:        ms,
		TTFTMs:    ttft,
		Chars:     q.PromptChars,
		Error:     at.Error,
		Tokens:    usage,
		// Body 是**实际发往上游**的请求体（不是客户端原始 body）：
		// 排查上游 400 时真正有用的是「我们到底发了什么」，参数收敛、
		// thinking 注入、模型改名都在这之后的 body 里。
		// 之前这里恒为 nil，payload_log 打开也拿不到请求体，只能靠猜。
		Body:            at.Payload,
		ErrorBody:       errorBodyOf(success, at),
		RecvAt:          res.RecvAt,
		SentAt:          at.SentAt,
		RespAt:          at.RespAt,
		MessagesCount:   q.MessagesCount,
		PromptCharsSent: q.PromptCharsSent,
		TrimApplied:     q.TrimApplied,
		TrimmedMsgCount: q.TrimmedMsgCount,
		ToolsCount:      q.ToolsCount,
		Quality:         q.Quality,
		IPInfo:          ipInfoOf(res),
		SessionFP:       res.SessionFP,
		SessionMsgCount: res.SessionMsgCount,
		PendingID:       res.PendingLogID,
	}
	// 上下文容量自动学习：成功就记下「这次发了多少字符、上游接住了」。
	// 按源内真实模型名记账（与预算/裁剪同一口径），写库放后台不阻塞响应。
	if success && res.Source != nil && q.PromptCharsSent > 0 {
		srcID := intOfAny(res.Source, "id")
		capModel := app.SourceRequestModelName(res.Source, model)
		chars := q.PromptCharsSent
		go s.App.CtxCapRecordOK(srcID, capModel, chars)
	}
	if success && res.Client != nil {
		// 扣费（在日志之后，需要 request_logs.id 关联）
		// 模块 F：计费按源内真实模型名（别名只对外展示），真名无费率时回落别名费率。
		billModel := app.SourceRequestModelName(res.Source, model)
		sourceID := intOfAny(res.Source, "id")
		// sourceKeyID 用于判定「是否用了贡献者自己的上游账号」——
		// 用到则只收平台服务费（×0.1）且不扣额度包 token
		keyID := 0
		if res.SourceKey != nil {
			keyID = intOfAny(res.SourceKey, "id")
		}
		// 必须与 LogRequest 同任务串行：BillingCharge 用后者返回的 logID 回写 cost；
		// 并发会让 UPDATE 早于 INSERT、静默丢 cost。队列见 app/billqueue.go。
		s.App.EnqueueBilling(func() {
			logID := s.App.LogRequest(p)
			// stream 透传：只有流式请求的消费才允许把余额扣成负数（透支口径）
			s.App.BillingCharge(res.Client, sourceID, keyID, billModel, model, usage, logID, stream)
		})
		return
	}
	s.App.EnqueueBilling(func() { s.App.LogRequest(p) })
}

// ---- 合并自 chat_part3.go ----

// 本文件由 chat.go 按职责拆分而来（原文件超 200 行硬上限）。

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

// anthropicQuotaGate 客户端日限额 + 余额门，口径与 handleChat 一致；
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

	// 输出上限封顶（顺序与 chat 端点一致：预算要用 max_tokens 预留输出）。
	// 上下文不再提前裁剪/拒绝，统一走 CtxApply（2026-12-15 移除估算裁剪）。
	s.App.ClampMaxOutput(upBody, src, model)
	res := s.App.CtxApply(upBody, src, model, c.Key)
	if res.Reject != "" {
		anthropicAPIError(w, 400, res.Reject, "context_budget_exceeded")
		return nil, false
	}
	return res.Body, true
}

// handleAnthropicMessages /v1/messages（Anthropic 客户端协议）
func (s *Server) handleAnthropicMessages(w http.ResponseWriter, r *http.Request, c *app.Client) {
	body, err := decodeJSONBody(r)
	if err != nil {
		anthropicAPIError(w, 400, "请求体必须是合法的 JSON", "invalid_request_error")
		return
	}

	// 会话身份必须在协议转换前用原始 Anthropic body 算：转换器是白名单重建，
	// conversation_id / session_id / chat_id 转换后会丢失（见 anthropic_to_chat.go）。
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

	// 内容安全检测：三条数据面各自独立，必须都挂；用转换后的 chatBody
	// （ModerationInputs 认 messages 结构）。sess 已在开头用原始 body 算好。
	if s.moderationCheck(w, r, chatBody, src, c, tierOfSrc(src), sess.Fingerprint) {
		return
	}

	upBody, ok := s.anthropicPrepare(w, chatBody, src, model, c)
	if !ok {
		return
	}
	// 等待期保活：与 chat 端点同口径，必须包在转发之前（见 stream_prelude.go）。
	if stream {
		if flusher, ok := w.(http.Flusher); ok {
			pre := newStreamPrelude(w, flusher)
			defer pre.Close()
			w = pre
		}
	}
	res := s.App.ProxyWithFailover(r.Context(), src, upBody, stream, model, c, tier, isAuto, sess)
	if res.Result != nil && res.Result.RiskBlocked {
		s.handleFinalRiskBlock(w, r, c, res.Source, model, tierOfSrc(src), res.Result, true, false)
		return
	}
	if res.Result == nil || !res.Result.OK {
		s.anthropicFailLog(res, c, model, stream)
		s.anthropicFail(w, res, model, stream, c)
		return
	}
	s.anthropicWriteSuccess(w, res, res.Result, model, c, stream)
}

// ---- 合并自 chat_part4.go ----

// 本文件由 chat.go 按职责拆分而来（原文件超 200 行硬上限）。

// AnthropicToChat 已移至 anthropic_to_chat.go（补齐 tools 转换后本文件超 240 行）。
// 这里只保留文件头说明，避免调用方找不到实现位置。

// handleCountTokens 已在 server.go 定义，这里复用 app.AnthropicCountTokensResponse

// ---------------------------------------------------------------- 小工具

func intOfMap(m map[string]any, k string) int {
	v, ok := m[k]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case int64:
		return int(x)
	case int:
		return x
	case float64:
		return int(x)
	}
	return 0
}

// WriteJSONRaw 原样输出 JSON 字节
func WriteJSONRaw(w http.ResponseWriter, code int, body []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	w.Write(body)
}

var (
	_ = bytes.NewReader
	_ = context.Background
)

// splitTypMsg 拆分 "type|message" 形式（内部传递用）
func splitTypMsg(s string) (typ, msg string) {
	if i := strings.Index(s, "|"); i >= 0 {
		return s[:i], s[i+1:]
	}
	return "internal_error", s
}

// countMessages 消息条数
func countMessages(v any) int {
	if arr, ok := v.([]any); ok {
		return len(arr)
	}
	return 0
}

// countTools 工具定义条数
func countTools(v any) int {
	switch t := v.(type) {
	case []any:
		return len(t)
	case map[string]any:
		return len(t)
	}
	return 0
}

// sentChars 实际发往上游的字符数（messages + tools）
func sentChars(body map[string]any) int {
	n := 0
	if arr, ok := body["messages"].([]any); ok {
		for _, m := range arr {
			if mm, ok := m.(map[string]any); ok {
				if s, ok := mm["content"].(string); ok {
					n += len([]rune(s))
				} else if blocks, ok := mm["content"].([]any); ok {
					for _, b := range blocks {
						if bm, ok := b.(map[string]any); ok {
							if t, ok := bm["text"].(string); ok {
								n += len([]rune(t))
							}
						}
					}
				}
			}
		}
	}
	if tools, ok := body["tools"]; ok && tools != nil {
		var b []byte
		var err error
		if b, err = json.Marshal(tools); err == nil {
			n += len([]rune(string(b)))
		}
	}
	return n
}

// applyResponseState 判定并记录本次请求的响应状态（模块 E）
// 详细决策记录已移入知识库与提交说明。
func (s *Server) applyResponseState(bag *app.QualityBag, at *app.AttemptResult, stream bool, r *http.Request, wroteAny bool, usage app.Usage, replyHead string, reqBody map[string]any) {
	if bag == nil || at == nil {
		return
	}
	if !s.App.QualityFlag("response_integrity") {
		return
	}
	// 客户端断开：请求上下文已取消且连接不可写
	clientAborted := r.Context().Err() != nil
	// 零用量判定：三个 token 计数全为 0 才算。只看 Total 不够——
	// 部分上游只填 prompt/completion 不填 total（Trae 就是这种），
	// 用 Total==0 会把它误判成「没用量」而实际有。
	zeroUsage := at.OK && usage.Prompt == 0 && usage.Completion == 0 && usage.Cached == 0
	state := s.App.ResponseStateClassify(app.ResponseStateInput{
		OK:                at.OK,
		HTTP:              at.HTTP,
		NoContent:         at.NoContent || (at.OK && !wroteAny),
		Body:              string(at.Body),
		Error:             at.Error,
		Stream:            stream,
		ClientAborted:     clientAborted,
		ZeroUsage:         zeroUsage,
		EchoedUserMessage: at.OK && app.TraeEchoedUserMessage(replyHead, reqMessages(reqBody)),
	})
	bag.State(state)
}

// reqMessages 从请求体里取 messages 列表（判定复读用）
//
// 只读不写，且对形状做防御：body 可能来自不同客户端协议，
// 拿不到就是空切片（判定层据此不做判定）。
func reqMessages(reqBody map[string]any) []any {
	if reqBody == nil {
		return nil
	}
	msgs, _ := reqBody["messages"].([]any)
	return msgs
}

// cooldownErrType 冷却拒绝时的 error.type：必须与 HTTP 状态码语义一致
// 详细决策记录已移入知识库与提交说明。
func cooldownErrType(code int) string {
	if code == 429 {
		return "rate_limit_exceeded"
	}
	return "no_source_available"
}

// ---- 合并自 chat_part5.go ----

// 本文件由 chat.go 按职责拆分而来（原文件超 200 行硬上限）。

// sessionHeaders 提取会话相关的请求头（供 app.SessionFingerprint 使用）
//
// 只取三个白名单头，不把整个 header 表传下去：一是没必要（指纹只用这几个），
// 二是避免把 Authorization 之类的敏感头带进下游缓存键的计算路径。
func sessionHeaders(r *http.Request) map[string]string {
	out := make(map[string]string, 3)
	for _, k := range []string{"X-Session-Id", "X-Conversation-Id", "X-Chat-Id"} {
		if v := strings.TrimSpace(r.Header.Get(k)); v != "" {
			out[k] = v
		}
	}
	return out
}
