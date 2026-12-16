// 数据面 /v1/chat/completions、/v1/responses、/v1/messages 的完整处理。
// 流程：鉴权 → 读体 → 日限额 → 余额门 → 协议转换 → 选源 → 预处理 → 故障切换 → 输出 → 日志/计费。
// 各阶段拆在同目录：chat_preflight.go / chat_select.go / chat_prepare.go / chat_write.go。
package httpsrv

import (
	"net/http"
	"strings"
	"time"

	"aiapigo/internal/app"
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
	// 用户能在日志页立刻看到接收时间，而不是等上游回来才「凭空冒出来」一条。
	//
	// 位置在选源之前：选源可能失败（无可用源/全部冷却），那种情况同样要有
	// 一行可看；它会在失败路径被回填成 status=0。
	// 写失败不阻断请求（日志是观测手段），此时 pendingLogID=0，结束走原 INSERT。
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
