// 数据面：/v1/chat/completions、/v1/responses、/v1/messages 的完整处理。
//
// 流程与 PHP v1/index.php 一致：
//
//	鉴权 → 读体 → 日限额 → 余额门 → 协议转换 → 选源 → 预处理 → 故障切换 → 输出 → 日志/计费
//
// 各阶段实现拆在同目录（原函数 397 行，超 50 行硬上限）：
//   - chat_preflight.go —— 读体 / 日限额 / 余额门 / 协议归一 / 消息校验
//   - chat_select.go    —— auto / family / 裸名 / 档位前缀 四种选源分支
//   - chat_prepare.go   —— 协议校验 / 参数拒绝 / 思考翻译 / 上下文预算
//   - chat_write.go     —— 失败 / 流式 / 非流式 三条输出路径
package httpsrv

import (
	"net/http"
	"strings"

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

	// 1.5) 建立不可变原始请求快照（2026-11-30 架构改造）
	//
	// 必须在选源**之前**：chatSelectSource 会原地改写 body["model"]，
	// 之后再建快照就取不到客户端原始请求名了。
	//
	// 这份快照一路带到故障转移，使备用源能够「从原始请求重新构建」，
	// 而不是继承主源裁剪后的结果（见 app/attempt_build.go 与 failover_raw.go）。
	clientModel, _ := body["model"].(string)
	raw := app.NewRawRequest(body, clientModel, stream, isResponses)

	// 2) 选源（同时得到会话身份，转发层复用同一个值，不重算）
	src, model, sess, ok := s.chatSelectSource(w, r, body, c)
	if !ok {
		return
	}
	// 响应侧没有协议转换的渠道（当前只有 kiro）直接拒绝，不进入转发。
	//
	// 选源阶段（app.SourceCandidates）已经跳过这类源，这里兜的是
	// 「会话绑定命中」等绕过排序的路径：宁可给一条明确的 501，
	// 也不让用户拿到 200 + 空流这种伪成功（审查 06 🔴4）。
	if app.ResponseSideUnsupported(strOf(src, "protocol")) {
		clientAPIError(w, app.ResponseSideUnsupportedMessage(strOf(src, "protocol")),
			http.StatusNotImplemented, "channel_protocol_unsupported")
		return
	}
	rawModel, _ := body["model"].(string)
	bare, tier := s.App.SplitModelPrefix(rawModel)
	isAuto := bare == "" || strings.EqualFold(bare, "auto")

	// 2.5) 内容安全检测（2026-12-08）—— **必须在发上游之前**
	//
	// 位置刻意选在「选源之后、预处理之前」：
	//   · 选源之后才知道这次用哪个源/档位，而检测范围可细化到
	//     「某个源的某个档位的某个账号」（见 app.ModerationInScope）；
	//   · 预处理会改写 body（思考翻译、上下文裁剪），而留证要的是
	//     **用户原始提交的内容**，所以要在改写之前扫。
	//
	// 命中即回 403 并落盘、按配置封禁账号，本次请求不会发到上游。
	// 未命中时只是一次本地字符串扫描（微秒级），不引入任何 IO。
	if s.moderationCheck(w, r, body, src, c, tierOfSrc(src), sess.Fingerprint) {
		return
	}

	// 2.6) dsh 会话头强制（2026-12-10）
	//
	// 位置：选源之后（要拿到本次的密钥行）、预处理之前（还没动 body）。
	// 判据只看**客户端原始请求**的 UA 与会话头，不看改写后的 body。
	//
	// 为什么默认拒绝而不是静默放行：dsh 不带会话头时只能退回内容指纹，
	// 长对话里指纹会漂移，同一段对话在多账号间来回跳——这正是反代渠道
	// 最明显的风控特征。让用户装一行命令，比事后排查「为什么老被限流」便宜。
	if s.dshSessionRequired(w, r, src, c, true) {
		return
	}

	// 3) 预处理（协议校验 / 参数拒绝 / 思考翻译 / 上下文预算）
	upBody, bag, qmeta, ok := s.chatPrepare(w, r, body, src, model, c, isResponses)
	if !ok {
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
	res := s.chatForward(w, r, raw, src, upBody, stream, model, c, tier, isAuto, bag, sess)

	// 5) 输出
	if res.Result == nil {
		clientAPIError(w, "上游请求失败（无可用密钥）", 502, "upstream_error")
		return
	}
	at := res.Result

	if !at.OK {
		if s.handleFinalRiskBlock(w, r, c, res.Source, model, tierOfSrc(src), at, false) {
			return
		}
		s.chatWriteFailure(w, r, res, at, c, model, stream, bag, qmeta)
		return
	}
	if stream {
		s.chatWriteStream(w, r, res, at, model, c, isResponses, bag, qmeta, upBody)
		return
	}
	s.chatWriteOnce(w, r, res, at, model, isResponses, bag, qmeta, upBody)
}

// chatForward 执行故障切换转发，并按最终成功的源补上游真实模型名
func (s *Server) chatForward(w http.ResponseWriter, r *http.Request, raw *app.RawRequest, src, upBody map[string]any, stream bool, model string, c *app.Client, tier *int, isAuto bool, bag *app.QualityBag, sess app.SessionIdentity) *app.FailoverResult {
	// 会话粘性 / 密钥独占（第 14 条）：sess 由选源阶段用**客户端原始请求**
	// 算出，这里原样传给转发层。
	//
	// 为什么不在这里用 upBody 重算（2026-12-01 修复）：upBody 已经过上下文
	// 裁剪，裁剪后 messages 与原始请求不同 → 指纹漂移 → 转发层读写不到
	// 选源阶段刚写的绑定键，表现为「切源再切回来会话数据错乱 / 账号漂移」。
	// 详见 app/failover_bindctx.go 文件头。
	//
	// 额外额度状态提示（需求：额度耗尽**不打断请求**，但必须让客户端知道
	// 「这份额度已用完/即将用完」）。
	//
	// 实现方式：写响应头而不是改响应体——改 body 会污染 OpenAI 兼容协议
	// （客户端可能严格校验字段），而响应头对任何客户端都是无害的附加信息。
	// 用 X- 前缀自定义头，避免与标准头冲突。
	//
	// 必须在转发**之前**写：响应头只能在首次 Write 之前设置，流式响应
	// 一旦开始就无法再追加头。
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
