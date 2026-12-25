// 数据面结果输出：失败路径 / 流式路径 / 非流式路径。
//
// 从 chat.go 的 handleChat 抽出（原函数 397 行，超 50 行硬上限）。
// 三条路径都要「写日志 + 扣费 + 回写响应状态」，顺序不能乱：
// 日志里的 usage 与扣费必须来自同一次解析，否则账单与请求日志对不上。
package httpsrv

import (
	"encoding/json"
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// chatWriteFailure 上游失败路径：logMsg 含源/密钥/真名只落日志，
// clientMsg 脱敏只提请求别名并返回客户端，避免泄露渠道与真实模型名。
func (s *Server) chatWriteFailure(w http.ResponseWriter, r *http.Request, res *app.FailoverResult, at *app.AttemptResult, c *app.Client, model string, stream, isResponses bool, bag *app.QualityBag, qmeta qualityMeta) {
	// 上游错误：区分「流式已开始」与「尚未开始」
	code := at.HTTP
	if code < 400 {
		code = 502
	}
	norm := at.UpstreamCodeNorm
	failText := quotaFailureText(at)
	// 排队/限流：改判 429 + Retry-After，避免客户端把 502 当成可立即重试。
	queueSec := queueRetryAfter(at, "")
	rateSec := rateLimitRetryAfter(at, "", norm)
	if queueSec > 0 {
		code = 429
		norm = app.CodeUpstreamQueue
		w.Header().Set("Retry-After", app.Itoa(queueSec))
	} else if rateSec > 0 {
		code = 429
		norm = app.CodeUpstreamRateLimit
		w.Header().Set("Retry-After", app.Itoa(rateSec))
	}
	// 全密钥不可用/限流：必须带 Retry-After，客户端 SDK 据此退避。
	// 排队/限流分支已按各自秒数设过头，这里不能再用 60 秒把它盖掉。
	if code == 429 && queueSec <= 0 && rateSec <= 0 {
		retry := at.RetryAfter
		if retry < 1 {
			retry = 60
		}
		w.Header().Set("Retry-After", app.Itoa(retry))
	}

	// 额度耗尽回写账号冷却：只喂确认是错误信封的正文（IsDefiniteErrorEnvelope），
	// 不喂整段 at.Body——正常回复里也可能含 "quota" 字样，会冤枉锁账号。
	// 限流优先：Trae 的限流文案先按限流冷却，不落进额度关键词。
	if rateSec > 0 && queueSec <= 0 {
		s.markRateLimitCooldownFromFailure(res, failText)
	} else {
		s.markQuotaCooldownFromFailure(res, failText)
	}

	logMsg := failureLogMessage(at, code)
	clientMsg := failureClientMessage(at, model)
	if queueSec > 0 {
		// 排队文案用登记表里那条「按 Retry-After 退避」的指引，
		// 而不是「上游返回异常，请稍后重试」——后者等于没说等多久。
		if hint := errDocHint(app.CodeUpstreamQueue); hint != "" {
			clientMsg = "模型 " + model + " " + hint
		}
	} else if rateSec > 0 {
		if hint := errDocHint(app.CodeUpstreamRateLimit); hint != "" {
			clientMsg = "模型 " + model + " " + hint
		}
	}

	// 模块 E：响应状态（失败路径）；诊断袋由流水线统一持有，这里从 ctx 取回尝试计数等字段
	bag = pipelineBag(r, bag)
	s.applyResponseState(bag, at, stream, r, false, app.Usage{}, "", nil)
	qmeta.Quality = bag.Snapshot()
	// 上游失败也要落日志（否则日志里看不到失败请求）
	s.logFailure(res, c, model, stream, code, logMsg, at.Body, qmeta)

	// error.type 必须与状态码语义一致，否则客户端 SDK 的重试策略会失准：
	// 上游回 429 时若仍写 upstream_error，SDK 会认为「不是限流」而立刻重试，
	// 把已经限流的上游再打一遍。这里优先用上游归一码（最精确），
	// 取不到时按状态码派生（见 errcodes.go 的 upstreamFailType）。
	typ := upstreamFailType(code, norm)
	if queueSec > 0 {
		typ = app.CodeUpstreamQueue
	}
	// 等待期保活已替客户端开了流（stream_prelude.go）：状态码已锁 200，
	// 只能补流内错误帧；否则仍写真实状态码 + JSON 错误体。
	if !writePreludeStreamError(w, isResponses, false, clientMsg, typ, code) {
		writeClientError(w, code, clientMsg, typ)
	}
}

// chatWriteStream 流式输出路径
//
// reqBody 是发往上游的请求体：仅用于「复读最后一条 user 消息」这类
// 伪成功响应的判定（见 app.TraeEchoedUserMessage），不参与输出。
func (s *Server) chatWriteStream(w http.ResponseWriter, r *http.Request, res *app.FailoverResult, at *app.AttemptResult, model string, c *app.Client, isResponses bool, bag *app.QualityBag, qmeta qualityMeta, reqBody map[string]any) {
	if at.StreamBody == nil {
		// 上游返回 2xx 但没有流：按一次性响应处理
		app.WriteChatResponse(w, at, isResponses, false)
		// 无流可读：没有 usage 来源，按零用量判（成功且有内容时会标 zero_usage）
		s.applyResponseState(bag, at, false, r, true, app.Usage{}, "", nil)
		qmeta.Quality = bag.Snapshot()
		s.finishLog(res, at, model, true, false, app.Usage{}, 0, qmeta)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		clientAPIError(w, "服务器不支持流式响应", 500, "internal_server_error")
		return
	}
	// 流式透支限制器：余额 > 0 时返回 nil（零开销），余额 ≤ 0 时按本次
	// 实际使用的源+模型算字符上限。判定与扣费口径一致：都按源内真实模型名
	// 取价（别名只是对外展示名），否则「同一个真模型走不同别名」会按两套价算限额。
	guard := s.App.StreamOverdraftGuard(c, intOfAny(res.Source, "id"), s.App.CapabilityModelNameFor(res.Source, model))
	// 本地缓存估算基准：同会话上一轮成功请求的 prompt 量（仅用于收尾 usage 展示，
	// 不参与扣费；见 app/sessioncache.go）。
	prevPrompt := 0
	if c != nil {
		prevPrompt = s.App.SessionCacheHint(c.KeyID, res.SessionFP)
	}
	outcome := app.PipeStreamRepWithCacheHint(w, flusher, at.StreamBody, isResponses, false,
		strings.ToLower(strOf(res.Source, "protocol")), model, s.App.RepCfgFor(c.Key), guard, prevPrompt)
	at.StreamBody.Close()
	ttft := -1
	if !at.SentAt.IsZero() && !outcome.FirstContentAt.IsZero() {
		ttft = int(outcome.FirstContentAt.Sub(at.SentAt).Milliseconds())
		if ttft < 0 {
			ttft = 0
		}
	}
	// 流式的 finish_reason / tool_calls_count 由转换器采集
	if outcome.FinishRsn != "" {
		bag.Finish(outcome.FinishRsn)
	}
	if outcome.ToolCalls > 0 {
		bag.ToolCalls(outcome.ToolCalls)
	}

	// 上游流内报错必须让客户端看见并按失败记账，
	// 不能当「200 + 半截正文」成功扣费（见 streamfail.go）。
	if streamFailed(outcome) {
		s.chatStreamFailure(w, r, res, at, model, isResponses, bag, qmeta, outcome)
		return
	}

	// 上游 2xx 但整条流没产出任何内容（空流 / 只有 [DONE]）：判失败。
	//
	// 改造前这条路径落到下面的 finishLog(success=true)：客户端拿到
	// 200 + 空流 + 正常 [DONE]（伪成功），平台照常扣费，日志还显示 ok。
	// 见 streamfail.go 的 streamNoContent / chatStreamEmpty。
	if streamNoContent(outcome) {
		s.chatStreamEmpty(w, r, res, at, model, isResponses, bag, qmeta, outcome)
		return
	}

	bag = pipelineBag(r, bag)
	s.applyResponseState(bag, at, true, r, outcome.WroteAny, outcome.Usage, outcome.Head, reqBody)
	qmeta.Quality = bag.Snapshot()
	qmeta.SessionCacheSource = outcome.CacheSource
	s.finishLog(res, at, model, true, true, outcome.Usage, ttft, qmeta)
}

// chatWriteOnce 非流式输出路径
//
// 部分反代上游**恒为 SSE**（即使客户端要非流式），必须先把整段事件流
// 聚合成 chat.completion，否则会把原始私有帧直接吐给客户端。
func (s *Server) chatWriteOnce(w http.ResponseWriter, r *http.Request, res *app.FailoverResult, at *app.AttemptResult, model string, isResponses bool, bag *app.QualityBag, qmeta qualityMeta, reqBody map[string]any) {
	at.Body = s.App.NormalizeNonStream(at.Body, strings.ToLower(strOf(res.Source, "protocol")), model)

	// 「思考吃光输出预算导致空回答」检测：必须在归一后判定（Trae 恒回 SSE），
	// 命中改判失败、不扣费，见 app/response_empty.go。
	if empty := app.DetectEmptyReplyFromReasoning(at.Body); empty.Matched {
		at.OK = false
		at.HTTP = 400
		at.UpstreamCodeNorm = "empty_reply_reasoning"
		at.Error = "空回答：finish_reason=length，reasoning_tokens=" + app.Itoa(empty.ReasoningTokens) +
			" 吃光输出预算，正文为空（completion_tokens=" + app.Itoa(empty.CompletionTokens) + "）"
		at.ClientMessage = "模型 " + model + " 本次回答为空：思考过程已消耗全部输出预算" +
			"（reasoning " + app.Itoa(empty.ReasoningTokens) + " token），未生成正文。" +
			"请调大 max_tokens / max_completion_tokens，或关闭思考后重试。"
		s.chatWriteFailure(w, r, res, at, res.Client, model, false, isResponses, bag, qmeta)
		return
	}

	// 上游 HTTP 200 但用错误信封报失败（Trae 4026、豆包 710022004 等）：
	// 归一后判定、按失败处理不扣费；须用严格结构判定，不能按关键词判。
	if app.IsDefiniteErrorEnvelope(at.Body) {
		at.OK = false
		at.UpstreamCode, at.UpstreamCodeNorm = app.UpstreamCodePair(at.Body)
		// 文案由 chatWriteFailure 按归一码从登记表取（含「怎么做」），
		// 这里不另写一份，避免两处文案分叉。
		s.chatWriteFailure(w, r, res, at, res.Client, model, false, isResponses, bag, qmeta)
		return
	}

	// 非流式：从响应体提取 usage 后写日志与扣费
	var up map[string]any
	var usage app.Usage
	var displayUsage app.Usage
	var cacheSource string
	if json.Unmarshal(at.Body, &up) == nil {
		usage = app.ExtractUsageTokens(up["usage"])
		// 网关侧本地缓存估算：上游未报命中（Trae 恒 0）时按同会话上一轮
		// prompt 量补展示值；扣费始终用上游原始 usage（usage 不被估算改写）。
		keyID := 0
		if res.Client != nil {
			keyID = res.Client.KeyID
		}
		est, src := s.App.ApplySessionCacheEstimate(keyID, res.SessionFP, usage)
		displayUsage, cacheSource = est, src
	}
	app.WriteChatResponseDisplayUsage(w, at, isResponses, false, displayUsage, cacheSource)
	// 非流式的 finish_reason / tool_calls_count 从响应体采
	bag = pipelineBag(r, bag)
	s.App.ResponseCaptureMeta(bag, string(at.Body))
	s.applyResponseState(bag, at, false, r, true, usage, nonStreamHead(at.Body), reqBody)
	qmeta.Quality = bag.Snapshot()
	qmeta.SessionCacheSource = cacheSource
	s.finishLog(res, at, model, true, false, usage, -1, qmeta)
}

// nonStreamHead 从非流式响应体里取正文开头，供复读判定
//
// 解析失败返回空串：判定层拿不到正文时不做判定（宁可不报，不误报）。
func nonStreamHead(body []byte) string {
	var j map[string]any
	if json.Unmarshal(body, &j) != nil {
		return ""
	}
	return app.ChatReplyText(j)
}
