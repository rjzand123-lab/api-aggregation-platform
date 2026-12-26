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
	s.handleV1Pipeline(w, r, c, s.chatInbound(isResponses))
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

// requestIDOrNil 从切换结果取请求 ID；失败路径兜底到上游尝试结果
func requestIDOrNil(res *app.FailoverResult, at *app.AttemptResult) string {
	if res != nil && res.RequestID != "" {
		return res.RequestID
	}
	if at != nil {
		return at.RequestID
	}
	return ""
}

func ipInfoOf(res *app.FailoverResult) app.IPInfo {
	if res == nil {
		return app.IPInfo{}
	}
	return res.IPInfo
}

// capabilityLogFields 从切换结果取能力快照 id 与上游模型版本（供 request_logs 追溯列）。
func capabilityLogFields(res *app.FailoverResult) (int64, string) {
	if res == nil {
		return 0, ""
	}
	return res.CapabilitySnapshotID, res.AttemptIdentity.UpstreamVersion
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
	snapID, upVer := capabilityLogFields(res)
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
		Body:                 reqPayload,
		ErrorBody:            errBody,
		RecvAt:               recvAt,
		SentAt:               recvAt,
		RespAt:               time.Now(),
		MessagesCount:        q.MessagesCount,
		PromptCharsSent:      q.PromptCharsSent,
		TrimApplied:          q.TrimApplied,
		TrimmedMsgCount:      q.TrimmedMsgCount,
		ToolsCount:           q.ToolsCount,
		ErrorSource:          classifyErrorSource(resultOf(res), code),
		IPInfo:               ipInfoOf(res),
		SessionFP:            res.SessionFP,
		SessionMsgCount:      res.SessionMsgCount,
		SessionID:            res.SessionID,
		PendingID:            pendingLogIDOf(res),
		RequestID:            requestIDOrNil(res, nil),
		CapabilitySnapshotID: snapID,
		UpstreamModelVersion: upVer,
		EstPromptTokens:      q.EstPromptTokens,
		EstEstimatorID:       q.EstEstimatorID,
		ThinkingSpecJSON:     q.ThinkingSpecJSON,
		ThinkingDowngrade:    q.ThinkingDowngrade,
		ContextTrimJSON:      q.ContextTrimJSON,
		ContextBudgetJSON:    q.ContextBudgetJSON,
		SessionCacheSource:   q.SessionCacheSource,
		Protocol:             logProtocol(q),
		UpstreamModel:        logUpstreamModel(res, resultOf(res), q),
		UpstreamStatus:       upstreamStatusOf(resultOf(res)),
		RetryCount:           logRetryCount(q),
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
	// ---- 阶段 5 上下文/思考诊断（预处理阶段填充，随 LogRequest 落库）----
	EstPromptTokens   int
	EstEstimatorID    string
	ThinkingSpecJSON  string
	ThinkingDowngrade string
	ContextTrimJSON   string
	ContextBudgetJSON string
	// SessionCacheSource 本地缓存命中估算来源（空=上游原始，gateway_estimate=网关估算）
	SessionCacheSource string
	// Protocol 入站协议名（openai / anthropic / responses），写 request_logs.protocol
	Protocol string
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
	snapID, upVer := capabilityLogFields(res)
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
		Body:                 at.Payload,
		ErrorBody:            errorBodyOf(success, at),
		RecvAt:               res.RecvAt,
		SentAt:               at.SentAt,
		RespAt:               at.RespAt,
		MessagesCount:        q.MessagesCount,
		PromptCharsSent:      q.PromptCharsSent,
		TrimApplied:          q.TrimApplied,
		TrimmedMsgCount:      q.TrimmedMsgCount,
		ToolsCount:           q.ToolsCount,
		Quality:              q.Quality,
		IPInfo:               ipInfoOf(res),
		SessionFP:            res.SessionFP,
		SessionMsgCount:      res.SessionMsgCount,
		SessionID:            res.SessionID,
		PendingID:            res.PendingLogID,
		RequestID:            requestIDOrNil(res, at),
		CapabilitySnapshotID: snapID,
		UpstreamModelVersion: upVer,
		EstPromptTokens:      q.EstPromptTokens,
		EstEstimatorID:       q.EstEstimatorID,
		ThinkingSpecJSON:     q.ThinkingSpecJSON,
		ThinkingDowngrade:    q.ThinkingDowngrade,
		ContextTrimJSON:      q.ContextTrimJSON,
		ContextBudgetJSON:    q.ContextBudgetJSON,
		SessionCacheSource:   q.SessionCacheSource,
		Protocol:             logProtocol(q),
		UpstreamModel:        logUpstreamModel(res, at, q),
		UpstreamStatus:       upstreamStatusOf(at),
		RetryCount:           logRetryCount(q),
	}
	// 上下文容量自动学习：成功就记下「这次发了多少字符、上游接住了」。
	// 按源内真实模型名记账（与预算/裁剪同一口径），写库放后台不阻塞响应。
	if success && res.Source != nil && q.PromptCharsSent > 0 {
		srcID := intOfAny(res.Source, "id")
		capModel := s.App.CapabilityModelNameFor(res.Source, model)
		chars := q.PromptCharsSent
		go s.App.CtxCapRecordOK(srcID, capModel, chars)
	}
	if success && res.Client != nil {
		// 扣费（在日志之后，需要 request_logs.id 关联）
		// 模块 F：计费按源内真实模型名（别名只对外展示），真名无费率时回落别名费率。
		billModel := s.App.CapabilityModelNameFor(res.Source, model)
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
			cost := s.App.BillingCharge(res.Client, sourceID, keyID, billModel, model, usage, logID, stream)
			// 阶段 7 T7.10：异常消费检测入窗（花费取本次计费金额）。
			s.App.RecordSpend(res.Client.KeyID, app.BillingUserID(res.Client), model, cost, s.App.Now())
		})
		// 本轮成功：记录 prompt 量作为同会话下一轮的本地缓存估算基准。
		// 写入失败不影响响应；按 (密钥, 会话指纹) 隔离，不跨用户复用。
		if success {
			s.App.SessionCacheRecord(res.Client.KeyID, res.SessionFP, usage)
		}
		return
	}
	s.App.EnqueueBilling(func() { s.App.LogRequest(p) })
}

// ---- 合并自 chat_part3.go ----

// 本文件由 chat.go 按职责拆分而来（原文件超 200 行硬上限）。

// anthropicWrite 成功路径输出（流式转发 / 非流式协议转换），并补齐诊断袋与质量元信息
func (s *Server) anthropicWriteSuccess(w http.ResponseWriter, res *app.FailoverResult, at *app.AttemptResult, model string, c *app.Client, stream bool, bag *app.QualityBag, qmeta qualityMeta) {
	if stream && at.StreamBody != nil {
		// 计费在 anthropicStream 内部收尾：usage 只有读完流才知道
		s.anthropicStream(w, res, at, model, c, bag, qmeta)
		return
	}
	// 非流式：chat → anthropic 形状
	var up map[string]any
	var usage app.Usage
	var displayUsage app.Usage
	var cacheSource string
	if err := json.Unmarshal(at.Body, &up); err == nil {
		// usage 必须从**上游 chat 响应体**取，而不是从转换后的 Anthropic 体：
		// 转换会把 prompt_tokens 改名成 input_tokens 且缓存字段可能被丢掉，
		// 用转换后的体重算会与 chat 端点算出两个不同的数。
		usage = app.ExtractUsageTokens(up["usage"])
		// 展示用估算：不改写 usage（真实值留给计费与下一轮基准）。
		keyID := 0
		if res.Client != nil {
			keyID = res.Client.KeyID
		}
		displayUsage, cacheSource = s.App.ApplySessionCacheEstimate(keyID, res.SessionFP, usage)
		if cacheSource != "" && displayUsage.Cached > 0 {
			if u, ok := up["usage"].(map[string]any); ok {
				d, _ := u["prompt_tokens_details"].(map[string]any)
				if d == nil {
					d = map[string]any{}
				}
				if firstInt(d, "cached_tokens") == 0 {
					d["cached_tokens"] = displayUsage.Cached
					u["prompt_tokens_details"] = d
				}
			}
		}
		out, _ := json.Marshal(app.ChatToAnthropicResponse(up))
		WriteJSONRaw(w, http.StatusOK, out)
	} else {
		// 上游返回的不是 JSON：原样透传（与 chat 端点同口径），
		// 此时解析不出 usage，按零用量记账——不是「不计费」，只是这次没有量。
		WriteJSONRaw(w, at.HTTP, at.Body)
	}
	// 响应已发出后才计费与回填日志：扣费失败/写日志失败都不能再影响客户端。
	// 诊断袋（含 attempt_count）需在写日志前取快照，否则 attempt_count 落不了库。
	if bag != nil {
		qmeta.Quality = bag.Snapshot()
	}
	qmeta.SessionCacheSource = cacheSource
	anthropicBill(s, res, at, model, false, usage, qmeta)
}

// anthropicFailLog 失败时写日志
//
// 对外只给脱敏文案，内部诊断（含源名/密钥/上游真名）只落日志——
// 这里原先直接把 res.Result.Error 返回给 Anthropic 客户端，属于信息泄露。
func (s *Server) anthropicFailLog(res *app.FailoverResult, c *app.Client, model string, stream bool, qmeta qualityMeta) {
	at := res.Result
	if at == nil || at.Error == "" {
		return
	}
	code := 502
	if at.HTTP >= 400 {
		code = at.HTTP
	}
	s.logFailure(res, c, model, stream, code, at.Error, at.Body, qmeta)
}

// anthropicSelectSource 选源并把实际模型名写回请求体
//
// 返回 (源, 模型名, 是否继续)。返回 false 表示已写出错误响应。
func (s *Server) anthropicSelectSource(w http.ResponseWriter, chatBody map[string]any, bare string, c *app.Client) (map[string]any, string, bool) {
	if bare == "" || strings.EqualFold(bare, "auto") {
		picked, m, rej := s.v1SelectAuto(c)
		if rej != nil {
			anthropicAPIError(w, rej.Code, rej.Message, rej.Type)
			return nil, "", false
		}
		chatBody["model"] = m
		return picked, m, true
	}
	picked, model, rej := s.v1SelectDirect(c, bare, nil)
	if rej != nil {
		anthropicAPIError(w, rej.Code, rej.Message, rej.Type)
		return nil, "", false
	}
	chatBody["model"] = model
	return picked, model, true
}

// anthropicPrepare 协议结构校验 → 参数分级拒绝 → 思考语义翻译
//
// 三步的顺序与 chat 端点完全一致（见 chat_prepare.go），错误形状换成
// Anthropic 的。返回 false 表示已写出错误响应。
func (s *Server) anthropicPrepare(w http.ResponseWriter, r *http.Request, chatBody map[string]any, src map[string]any, model string, c *app.Client, bag *app.QualityBag) (map[string]any, qualityMeta, bool) {
	prepared, rej := s.v1Prepare(chatBody, src, model, c)
	if rej != nil {
		anthropicAPIError(w, rej.Code, rej.Message, rej.Type)
		return nil, qualityMeta{}, false
	}
	prepared.Meta.Protocol = "anthropic"
	// 诊断袋与 chat 端点共用同一套（参数档案、换源漂移、协议入/出），
	// 协议入固定 anthropic（/v1/messages 的入站协议）。
	s.chatFillDiagnostics(bag, chatBody, prepared.UpBody, src, model, c, "anthropic")
	return prepared.UpBody, prepared.Meta, true
}

// handleAnthropicMessages /v1/messages（Anthropic 客户端协议），与 chat 共用统一流水线
func (s *Server) handleAnthropicMessages(w http.ResponseWriter, r *http.Request, c *app.Client) {
	s.handleV1Pipeline(w, r, c, s.messagesInbound())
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

// sessionHeaders 提取会话相关的请求头（供 app.SessionFingerprint / SessionIdentityOf 使用）
//
// 只取白名单头，不把整个 header 表传下去：一是没必要（指纹只用这几个），
// 二是避免把 Authorization 之类的敏感头带进下游缓存键的计算路径。
// 详细决策记录已移入知识库与提交说明。
func sessionHeaders(r *http.Request) map[string]string {
	out := make(map[string]string, len(sessionHeaderNames))
	for _, k := range sessionHeaderNames {
		if v := strings.TrimSpace(r.Header.Get(k)); v != "" {
			out[k] = v
		}
	}
	return out
}
