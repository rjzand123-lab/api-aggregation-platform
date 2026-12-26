// 数据面统一请求流水线：chat（/v1/chat/completions、/v1/responses）与 /v1/messages 共用同一骨架。
// 入站协议差异全部经 v1Inbound 注入；占位日志、诊断袋、Raw 快照、尝试计数与 dsh 闸门由本层统一持有，
// 两个入口不再各写一份。
package httpsrv

import (
	"context"
	"net/http"
	"strings"
	"time"

	"aiapigo/internal/app"
	"aiapigo/internal/observability"
)

// v1Inbound 入站协议适配：把「协议差异」全部收敛到这几个回调里，流水线本身保持协议无关。
type v1Inbound struct {
	// isResponses Responses 协议（chat 路由用）
	isResponses bool
	// anthropic /v1/messages 协议：错误形状、流式输出与计费走 Anthropic 路径
	anthropic bool
	// preflight 读体 + 准入 + 协议转换 + 消息校验；失败时已写出错误响应
	preflight func(w http.ResponseWriter, r *http.Request, c *app.Client) (map[string]any, bool)
	// selectSource 选源；sess 由入站层用原始请求算出（透传转发层，不重算）
	selectSource func(w http.ResponseWriter, r *http.Request, chatBody map[string]any, c *app.Client) (map[string]any, string, app.SessionIdentity, bool)
	// prepare 预处理（协议校验 / 参数拒绝 / 思考翻译 / 上下文预算）；bag 由流水线统一创建后传入
	prepare func(w http.ResponseWriter, r *http.Request, chatBody, src map[string]any, model string, c *app.Client, bag *app.QualityBag) (map[string]any, qualityMeta, bool)
	// writeOutput 结果输出（流式与非流式）；已回填占位行时由调用方标记 written
	writeOutput func(w http.ResponseWriter, r *http.Request, res *app.FailoverResult, at *app.AttemptResult, model string, c *app.Client, stream bool, bag *app.QualityBag, qmeta qualityMeta, upBody map[string]any)
}

// chatInbound /v1/chat/completions 与 /v1/responses 的入站适配。
func (s *Server) chatInbound(isResponses bool) v1Inbound {
	return v1Inbound{
		isResponses: isResponses,
		preflight: func(w http.ResponseWriter, r *http.Request, c *app.Client) (map[string]any, bool) {
			return s.chatPreflight(w, r, c, isResponses)
		},
		// 选源阶段同时得到会话身份（用原始 body 算），转发层复用同一个值不重算。
		selectSource: func(w http.ResponseWriter, r *http.Request, body map[string]any, c *app.Client) (map[string]any, string, app.SessionIdentity, bool) {
			return s.chatSelectSource(w, r, body, c)
		},
		prepare: func(w http.ResponseWriter, r *http.Request, body, src map[string]any, model string, c *app.Client, bag *app.QualityBag) (map[string]any, qualityMeta, bool) {
			return s.chatPrepare(w, r, body, src, model, c, isResponses, bag)
		},
		writeOutput: func(w http.ResponseWriter, r *http.Request, res *app.FailoverResult, at *app.AttemptResult, model string, c *app.Client, stream bool, bag *app.QualityBag, qmeta qualityMeta, upBody map[string]any) {
			if stream {
				s.chatWriteStream(w, r, res, at, model, c, isResponses, bag, qmeta, upBody)
				return
			}
			s.chatWriteOnce(w, r, res, at, model, isResponses, bag, qmeta, upBody)
		},
	}
}

// messagesInbound /v1/messages 的入站适配：读体、Anthropic 限额、协议转换、绑定优先选源、Anthropic 输出。
// 与 chat 的差异只在协议形状（错误/原始快照/输出/计费），其余步骤全部复用流水线。
func (s *Server) messagesInbound() v1Inbound {
	return v1Inbound{
		anthropic: true,
		preflight: func(w http.ResponseWriter, r *http.Request, c *app.Client) (map[string]any, bool) {
			return s.messagesPreflight(w, r, c)
		},
		selectSource: func(w http.ResponseWriter, r *http.Request, body map[string]any, c *app.Client) (map[string]any, string, app.SessionIdentity, bool) {
			// 会话身份用原始 Anthropic body 算（转换器是白名单重建，会话字段会丢）。
			sess := app.SessionIdentityForRaw(sessionHeaders(r), rawInboundBodyFrom(r.Context()), body, c.Key, time.Now())
			rawModel, _ := body["model"].(string)
			bare, tier := s.App.SplitModelPrefix(rawModel)
			src, model, ok := s.anthropicSelectSourceWithBound(w, r, body, bare, tier, c, sess)
			return src, model, sess, ok
		},
		prepare: func(w http.ResponseWriter, r *http.Request, body, src map[string]any, model string, c *app.Client, bag *app.QualityBag) (map[string]any, qualityMeta, bool) {
			return s.anthropicPrepare(w, r, body, src, model, c, bag)
		},
		writeOutput: func(w http.ResponseWriter, r *http.Request, res *app.FailoverResult, at *app.AttemptResult, model string, c *app.Client, stream bool, bag *app.QualityBag, qmeta qualityMeta, upBody map[string]any) {
			s.anthropicWriteSuccess(w, res, at, model, c, stream, bag, qmeta)
		},
	}
}

// messagesPreflight /v1/messages 前置校验：读体 → 协议转换 → 限额 → 消息校验；失败时按 Anthropic 形状写错误。
// 返回的 chatBody 是「工作副本」：选源会原地改 model，会话身份由 selectSource 用原始 body 计算。
func (s *Server) messagesPreflight(w http.ResponseWriter, r *http.Request, c *app.Client) (map[string]any, bool) {
	body, err := decodeJSONBody(r)
	if err != nil {
		anthropicAPIError(w, bodyDecodeCode(err), bodyDecodeMsg(err), "")
		return nil, false
	}
	// 原始 Anthropic body 留给 selectSource 提取会话字段（metadata / 会话别名等转换后会丢）。
	setRawInboundBody(r, body)
	chatBody := AnthropicToChat(body)
	if rej := s.v1QuotaGate(r, c); rej != nil {
		anthropicAPIError(w, rej.Code, rej.Message, rej.Type)
		return nil, false
	}
	if msg, code, typ := app.ValidateMessages(chatBody); code != 0 {
		anthropicAPIError(w, code, msg, typ)
		return nil, false
	}
	return chatBody, true
}

// handleV1Pipeline 统一流水线入口：前置准入 → 原始快照 → 占位日志 → 选源 → 内容安全 →
// dsh 闸门 → 预处理 → 尝试计数 → 等待期保活 → 故障切换转发 → 输出 → 日志/计费。
func (s *Server) handleV1Pipeline(w http.ResponseWriter, r *http.Request, c *app.Client, in v1Inbound) {
	// 原始入站 body 承载器：messagesPreflight 写入原始 Anthropic body，selectSource 读取。
	r = r.WithContext(context.WithValue(r.Context(), rawInboundBodyKey{}, &rawInboundBody{}))
	// 1) 入站协议前置校验（读体、限额、协议转换、消息校验）；失败已写错误响应
	chatBody, ok := in.preflight(w, r, c)
	if !ok {
		return
	}
	stream, _ := chatBody["stream"].(bool)
	clientModel, _ := chatBody["model"].(string)

	// 阶段 7 T7.6：模型权限（allowed_models）在记账/选源之前拦下。
	// 放在这里而不是 preflight：此时还没写占位日志、没选源、没碰上游，
	// 拒绝路径与 IP 限制一致——零上游调用、零计费、不写成功 request_logs。
	// 选源后还要再查一次（chatBody["model"] 可能被 auto/族模式改写成别的模型）。
	if s.v1AccessModelDeny(w, r, c, clientModel, in.anthropic) {
		return
	}

	// 2) 原始请求快照：必须在选源/预处理改写 body 之前建（切源从原始请求重建）。
	// 传的是入站协议转换后的 chat 形状（/v1/messages 为 AnthropicToChat 的结果，
	// 原因是 app.ProxyWithFailoverRaw / BuildAttemptRequest 只认 chat 形状）。
	// NewRawRequest 内部深拷贝，占位日志与后续 body 改写都不影响它。
	raw := app.NewRawRequest(chatBody, clientModel, stream, in.isResponses)

	// 3) 占位日志行：请求一进来就落一行 status=2「进行中」，结束时回填同一行
	pending, ctx := s.beginPending(r, c, clientModel, stream, raw, in)
	r = r.WithContext(ctx)
	defer pending.abandonIfNeeded()
	// 阶段 5：原文保留默认关闭（raw_request_store=0）；开启后也只存脱敏副本，
	// 请求 ID 为空或 DB 不可用时静默跳过，不影响请求。
	if rid := observability.RequestIDFrom(r.Context()); rid != "" && raw != nil {
		s.App.MaybeStoreRawRequest(rid, raw.Body)
	}

	// 4) 诊断袋：本层统一持有，预处理与输出路径共用同一份；尝试计数实时写入 attempt_count
	bag := s.App.NewQualityBag()
	r = r.WithContext(withPipelineBag(r.Context(), bag))

	// 5) 选源
	src, model, sess, ok := in.selectSource(w, r, chatBody, c)
	if !ok {
		pending.finish("选源失败：模型没有可用的 API 源（不存在/已禁用/已限流）")
		return
	}
	// 响应侧没有协议转换的渠道（当前只有 kiro）直接拒绝，不进入转发
	if app.ResponseSideUnsupported(strOf(src, "protocol")) {
		pending.finish("渠道不支持响应侧协议转换（未发送上游）")
		if in.anthropic {
			anthropicAPIError(w, http.StatusNotImplemented,
				app.ResponseSideUnsupportedMessage(strOf(src, "protocol")), "channel_protocol_unsupported")
		} else {
			clientAPIError(w, app.ResponseSideUnsupportedMessage(strOf(src, "protocol")),
				http.StatusNotImplemented, "channel_protocol_unsupported")
		}
		return
	}
	rawModel, _ := chatBody["model"].(string)
	bare, tier := s.App.SplitModelPrefix(rawModel)
	isAuto := bare == "" || strings.EqualFold(bare, "auto")

	// 阶段 7 T7.6：选源之后复查模型权限 + 源权限。
	// auto 模式或族模式会把 model 改写成源内实际模型，只查一次会漏；
	// 而源权限（allowed_sources）只有拿到源行才能判。
	// 两步都在「预处理 → 转发」之前，拒绝即结束请求，不写成功日志、不扣费。
	if s.v1AccessModelDeny(w, r, c, rawModel, in.anthropic) {
		pending.finish("模型权限不足：该 API 密钥未授权调用此模型（未发送上游）")
		return
	}
	if s.v1AccessSourceDeny(w, r, c, src, in.anthropic) {
		pending.finish("源权限不足：该 API 密钥未授权使用此 API 源（未发送上游）")
		return
	}

	// 6) 内容安全检测：选源后、预处理前，留证要的是用户原始内容
	if s.moderationCheck(w, r, chatBody, src, c, tierOfSrc(src), sess.Fingerprint) {
		pending.finish("内容安全检测拦截（未发送上游）")
		return
	}

	if s.App.PluginDeny(r.Context(), observability.RequestIDFrom(r.Context()), tierOfSrc(src), stream) {
		pending.finish("附加风控拒绝（未发送上游）")
		if in.anthropic {
			anthropicAPIError(w, 403, "请求被风控拒绝", "permission_error")
		} else {
			clientAPIError(w, "请求被风控拒绝", 403, "permission_error")
		}
		return
	}
	// 7) dsh 会话头强制：选源后、预处理前，按已解析的会话身份判定（显式来源或平台生成）
	if s.dshSessionRequired(w, r, src, c, sess, !in.anthropic) {
		pending.finish("缺少会话标识，按规则拒绝（未发送上游）")
		return
	}

	// 8) 预处理（协议校验 / 参数拒绝 / 思考翻译 / 上下文预算）
	upBody, qmeta, ok := in.prepare(w, r, chatBody, src, model, c, bag)
	if !ok {
		pending.finish("请求预处理未通过（协议/参数/上下文预算，未发送上游）")
		return
	}

	// 9) 尝试计数：每次真正发上游就 +1，并实时写进诊断袋
	counter := app.NewAttemptCounter(func(total int) {
		bag.Set(map[string]any{"attempt_count": total})
	})
	r = r.WithContext(app.WithAttemptCounter(r.Context(), counter))
	// 等待期保活：上游长 prompt 时客户端一个字节都收不到就会自己断开，必须包在转发之前
	if stream {
		if flusher, ok := w.(http.Flusher); ok {
			pre := newStreamPrelude(w, flusher)
			defer pre.Close()
			w = pre
		}
	}
	res := s.chatForward(w, r, raw, src, upBody, stream, model, c, tier, isAuto, bag, sess)

	// 10) 输出
	if res.Result == nil {
		msg := "上游请求失败（无可用密钥）"
		if in.anthropic {
			if !writePreludeStreamError(w, false, true, msg, "upstream_error", 502) {
				anthropicAPIError(w, 502, msg, "upstream_error")
			}
		} else if !writePreludeStreamError(w, in.isResponses, false, msg, "upstream_error", 502) {
			clientAPIError(w, msg, 502, "upstream_error")
		}
		return
	}
	at := res.Result
	if !at.OK {
		if s.handleFinalRiskBlock(w, r, c, res.Source, model, tierOfSrc(src), at, in.anthropic, in.isResponses) {
			// 内容拦截是本地结论，不产生上游用量、也不写 request_logs：占位行交给 defer 收尾
			return
		}
		// 以下失败输出路径会经 LogRequest 回填占位行（PendingID），不再走兜底
		pending.markWritten()
		if in.anthropic {
			qmeta.Quality = bag.Snapshot()
			s.anthropicFailLog(res, c, model, stream, qmeta)
			s.anthropicFail(w, res, model, stream, c)
			return
		}
		s.chatWriteFailure(w, r, res, at, c, model, stream, in.isResponses, bag, qmeta)
		return
	}
	// 成功输出同样在内部完成回填
	pending.markWritten()
	in.writeOutput(w, r, res, at, model, c, stream, bag, qmeta, upBody)
}

// chatForward 执行故障切换转发，并按最终成功的源补上游真实模型名
func (s *Server) chatForward(w http.ResponseWriter, r *http.Request, raw *app.RawRequest, src, upBody map[string]any, stream bool, model string, c *app.Client, tier *int, isAuto bool, bag *app.QualityBag, sess app.SessionIdentity) *app.FailoverResult {
	// 会话粘性 / 密钥独占：sess 由选源阶段用客户端原始请求算出，这里原样传给转发层，
	// 不能用裁剪后的 upBody 重算（指纹会漂移，见 app/failover_bindctx.go）。
	// 额度状态提示走 X- 前缀响应头（不改 body），必须在转发前写。
	s.annotateExtraGrant(w, c, src)

	// 会话头观测（调试开启时才写）：只在粘性/独占对该源生效时观测——关着的源这条日志毫无意义。
	// 观测也用 sess.Fingerprint（与绑定读写同一个值），否则日志里的指纹与实际绑定键对不上。
	if s.App.SessionAffinityEnabled(src) || s.App.KeyExclusiveEnabled(src) {
		s.observeSessionHeaders(sessionHeaders(r), sess.Fingerprint, intOfAny(src, "id"),
			observability.RequestIDFrom(r.Context()))
	}

	// 阶段 5：把客户端密钥行注入 ctx，供重试链的 ctxOverflowTrimRetry 读取
	// 密钥级裁剪偏好（trim_accept 三态）；拿不到时该函数自行回查/保守拒绝。
	fwdCtx := r.Context()
	if c != nil {
		fwdCtx = app.WithCtxTrimKey(fwdCtx, c.Key)
	}
	// 本次请求归一化会话 ID（显式或平台生成）注入 ctx，供上游构建（WorkBuddy 旧会话接续）使用
	clientKeyID := 0
	if c != nil {
		clientKeyID = c.KeyID
	}
	fwdCtx = app.WithSessionContext(fwdCtx, sess.SessionID, clientKeyID)
	res := s.App.ProxyWithFailoverRaw(fwdCtx, raw, src, upBody, stream, model, c, tier, isAuto, sess)

	// 模块 B/F：按**最终成功的源**解析身份并补上游真实模型名；故障切换后最终源可能已不是初始 src。
	finalID := s.App.ResolveModelIdentityFor(res.Source, model)
	if res.AttemptIdentity.UpstreamModel == "" && res.AttemptIdentity.SourceModelID == "" {
		res.AttemptIdentity = finalID
	}
	if res.CapabilitySnapshotID == 0 {
		res.CapabilitySnapshotID = s.App.SnapshotForIdentity(intOfAny(res.Source, "id"), res.AttemptIdentity)
	}
	if res.Result != nil {
		if res.Result.Identity.UpstreamModel == "" && res.Result.Identity.SourceModelID == "" {
			res.Result.Identity = res.AttemptIdentity
		}
		if res.Result.BindingID == 0 {
			res.Result.ProviderID = res.AttemptIdentity.ProviderID
			res.Result.BindingID = res.AttemptIdentity.BindingID
			res.Result.UpstreamVersion = res.AttemptIdentity.UpstreamVersion
		}
		if res.Result.CapabilitySnapshotID == 0 {
			res.Result.CapabilitySnapshotID = res.CapabilitySnapshotID
		}
	}
	if up := app.UpstreamModelName(res.AttemptIdentity); up != "" {
		bag.Set(map[string]any{"upstream_model": app.TruncRunesEllipsis(up, 100)})
	}
	return res
}

// withPipelineBag 把诊断袋放进 ctx（流水线创建，预处理/输出路径与 chatForward 共用同一份）
func withPipelineBag(ctx context.Context, bag *app.QualityBag) context.Context {
	return context.WithValue(ctx, pipelineBagKey{}, bag)
}

// pipelineBag 从 ctx 取回诊断袋；没有（测试/旧路径）则用传入的兜底
func pipelineBag(r *http.Request, fallback *app.QualityBag) *app.QualityBag {
	if r != nil {
		if bag, ok := r.Context().Value(pipelineBagKey{}).(*app.QualityBag); ok && bag != nil {
			return bag
		}
	}
	return fallback
}

// pendingGuard 占位行收尾状态（随流水线一次请求持有）。
type pendingGuard struct {
	id      int64
	app     *app.App
	written bool // 是否已由 LogRequest 回填（回填后不再走 abandon 兜底）
}

// markWritten 输出路径将回填占位行：标记不再走 abandon 兜底。
func (p *pendingGuard) markWritten() {
	if p != nil {
		p.written = true
	}
}

// finish 显式收尾占位行（带具体原因），让用户知道为什么这条没有用量。
func (p *pendingGuard) finish(msg string) {
	if p != nil && p.id > 0 {
		p.app.AbandonPendingLog(p.id, msg)
	}
}

// abandonIfNeeded defer 兜底：提前拒绝的分支不写 request_logs，不标记就永远停在「进行中」。
func (p *pendingGuard) abandonIfNeeded() {
	if p != nil && !p.written && p.id > 0 {
		p.app.AbandonPendingLog(p.id, "请求在上游之前结束（未产生用量）")
	}
}

// beginPending 创建占位行并把 pendingID/requestID/raw 快照放进 ctx（转发层据此重建与闭环）。
func (s *Server) beginPending(r *http.Request, c *app.Client, clientModel string, stream bool, raw *app.RawRequest, in v1Inbound) (*pendingGuard, context.Context) {
	rid := observability.RequestIDFrom(r.Context())
	var id int64
	if s.App != nil {
		id = s.App.BeginPendingLog(app.LogParams{
			Client:             c,
			Model:              clientModel,
			Stream:             stream,
			RequestID:          rid,
			Protocol:           inboundProtocolName(in),
			ConcurrencyAtStart: app.ConcurrencySnapshot(),
		}, time.Now())
	}
	ctx := app.WithPendingLogID(r.Context(), id)
	// 把统一请求 ID 放进 app 层 ctx：转发层带回 FailoverResult，各输出路径写日志时闭环
	ctx = observability.WithRequestID(ctx, rid)
	if raw != nil {
		ctx = context.WithValue(ctx, rawRequestKey{}, raw)
	}
	return &pendingGuard{id: id, app: s.App}, ctx
}

// rawRequestFrom 从 ctx 取原始请求快照（pipeline 放入，供诊断与测试断言）
func rawRequestFrom(ctx context.Context) *app.RawRequest {
	if ctx == nil {
		return nil
	}
	if raw, ok := ctx.Value(rawRequestKey{}).(*app.RawRequest); ok {
		return raw
	}
	return nil
}

// pipelineBagKey 诊断袋在 ctx 里的键（私有类型，避免与其他包冲突）
type pipelineBagKey struct{}

// rawRequestKey 原始请求快照在 ctx 里的键
type rawRequestKey struct{}

// rawInboundBodyKey 原始入站 body 承载器在 ctx 里的键（messages 入口用）
type rawInboundBodyKey struct{}

// rawInboundBody 原始入站 body 的承载器
type rawInboundBody struct {
	body map[string]any
}

// setRawInboundBody 记录原始入站 body（仅 messagesPreflight 调用）
func setRawInboundBody(r *http.Request, body map[string]any) {
	if r == nil {
		return
	}
	if h, ok := r.Context().Value(rawInboundBodyKey{}).(*rawInboundBody); ok && h != nil {
		h.body = body
	}
}

// rawInboundBodyFrom 取原始入站 body（没有则返回 nil）
func rawInboundBodyFrom(ctx context.Context) map[string]any {
	if ctx == nil {
		return nil
	}
	if h, ok := ctx.Value(rawInboundBodyKey{}).(*rawInboundBody); ok && h != nil {
		return h.body
	}
	return nil
}
