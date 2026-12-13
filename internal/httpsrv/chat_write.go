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

// chatWriteFailure 上游失败路径
//
// 两条消息彻底分开：
//   - logMsg    完整诊断，含源名/源id/密钥id/上游真实模型名 → **只落日志**
//   - clientMsg 脱敏文案，只提客户端自己请求的模型别名     → **返回客户端**
//
// 之前把同一份 msg 既写日志又返回客户端，导致终端用户看到
// 「源「moss」#77 模型 nex-n2.6-2026-11-05：上游返回 HTTP 400」——
// 渠道商、源编号、真实模型名全泄了，而他请求的明明是别名 deepseek-flash。
func (s *Server) chatWriteFailure(w http.ResponseWriter, r *http.Request, res *app.FailoverResult, at *app.AttemptResult, c *app.Client, model string, stream bool, bag *app.QualityBag, qmeta qualityMeta) {
	// 上游错误：区分「流式已开始」与「尚未开始」
	code := at.HTTP
	if code < 400 {
		code = 502
	}
	// 上游排队：改判 429 + Retry-After，别让客户端把「等 30 秒」当成
	// 403（不重试）或 502（立刻重试，把排队的上游再打一遍）。
	queueSec := queueRetryAfter(at, "")
	if queueSec > 0 {
		code = 429
		w.Header().Set("Retry-After", app.Itoa(queueSec))
	}
	// 全密钥不可用/限流：必须带 Retry-After，客户端 SDK 据此退避。
	// 此前只有「选源阶段就失败」的路径设了这个头，走到 failover 失败返回
	// 的 429 没有头，SDK 会立刻重试 → 把已经限流的上游再打一遍。
	// 排队分支已按上游给的秒数设过头，这里不能再用 60 秒把它盖掉。
	if code == 429 && queueSec <= 0 {
		retry := at.RetryAfter
		if retry < 1 {
			retry = 60
		}
		w.Header().Set("Retry-After", app.Itoa(retry))
	}

	// 额度耗尽回写账号冷却（2026-12-10）：上游可能用「200 + 错误信封」报额度用尽，
	// 此时 failover 层只看到 200 不会冷却该账号，会话会反复撞同一把空账号。
	//
	// 只喂**确认是错误信封**的正文（IsDefiniteErrorEnvelope），不喂整段 at.Body：
	// at.Body 在某些失败路径上是上游正常响应体，里面可能因为用户提问而含
	// "quota" 字样——拿它判额度会把健康账号冤枉地锁到次日。
	s.markQuotaCooldownFromFailure(res, quotaFailureText(at))

	logMsg := failureLogMessage(at, code)
	clientMsg := failureClientMessage(at, model)
	if queueSec > 0 {
		// 排队文案用登记表里那条「按 Retry-After 退避」的指引，
		// 而不是「上游返回异常，请稍后重试」——后者等于没说等多久。
		if hint := errDocHint(app.CodeUpstreamQueue); hint != "" {
			clientMsg = "模型 " + model + " " + hint
		}
	}

	// 模块 E：响应状态（失败路径）
	s.applyResponseState(bag, at, stream, r, false, app.Usage{}, "", nil)
	qmeta.Quality = bag.Snapshot()
	// 上游失败也要落日志（否则日志里看不到失败请求）
	s.logFailure(res, c, model, stream, code, logMsg, at.Body, qmeta)

	// error.type 必须与状态码语义一致，否则客户端 SDK 的重试策略会失准：
	// 上游回 429 时若仍写 upstream_error，SDK 会认为「不是限流」而立刻重试，
	// 把已经限流的上游再打一遍。这里优先用上游归一码（最精确），
	// 取不到时按状态码派生（见 errcodes.go 的 upstreamFailType）。
	typ := upstreamFailType(code, at.UpstreamCodeNorm)
	if queueSec > 0 {
		typ = app.CodeUpstreamQueue
	}
	writeClientError(w, code, clientMsg, typ)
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
	guard := s.App.StreamOverdraftGuard(c, intOfAny(res.Source, "id"), app.SourceRequestModelName(res.Source, model))
	outcome := app.PipeStreamRep(w, flusher, at.StreamBody, isResponses, false,
		strings.ToLower(strOf(res.Source, "protocol")), model, s.App.RepCfgFor(c.Key), guard)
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

	// 上游在流内报错（Trae event:error / 豆包 STREAM_ERROR / Qoder error）：
	// 必须让客户端看见，并按失败记账。
	//
	// 此前 outcome.ErrMsg 被采集了却**没有任何地方读**，于是
	// 「HTTP 200 + 半截正文 + 正常 [DONE]」被当成成功，还照常扣费。
	// 详见 streamfail.go 的模块注释。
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

	s.applyResponseState(bag, at, true, r, outcome.WroteAny, outcome.Usage, outcome.Head, reqBody)
	qmeta.Quality = bag.Snapshot()
	s.finishLog(res, at, model, true, true, outcome.Usage, ttft, qmeta)
}

// chatWriteOnce 非流式输出路径
//
// 部分反代上游**恒为 SSE**（即使客户端要非流式），必须先把整段事件流
// 聚合成 chat.completion，否则会把原始私有帧直接吐给客户端。
func (s *Server) chatWriteOnce(w http.ResponseWriter, r *http.Request, res *app.FailoverResult, at *app.AttemptResult, model string, isResponses bool, bag *app.QualityBag, qmeta qualityMeta, reqBody map[string]any) {
	at.Body = s.App.NormalizeNonStream(at.Body, strings.ToLower(strOf(res.Source, "protocol")), model)

	// 「思考吃光输出预算导致空回答」检测（2026-12-02 P0 修复）。
	//
	// 必须在归一之后判定：部分反代上游（Trae/Qoder）即使 stream=false 也回 SSE，
	// 归一前是事件流，解析不出 usage/reasoning_tokens。归一后才是标准
	// chat.completion，检测才有意义。
	//
	// 命中时改判为失败：给用户可操作的文案、不扣费、记失败日志。
	// 详见 app/response_empty.go 的模块注释。
	if empty := app.DetectEmptyReplyFromReasoning(at.Body); empty.Matched {
		at.OK = false
		at.HTTP = 400
		at.UpstreamCodeNorm = "empty_reply_reasoning"
		at.Error = "空回答：finish_reason=length，reasoning_tokens=" + app.Itoa(empty.ReasoningTokens) +
			" 吃光输出预算，正文为空（completion_tokens=" + app.Itoa(empty.CompletionTokens) + "）"
		at.ClientMessage = "模型 " + model + " 本次回答为空：思考过程已消耗全部输出预算" +
			"（reasoning " + app.Itoa(empty.ReasoningTokens) + " token），未生成正文。" +
			"请调大 max_tokens / max_completion_tokens，或关闭思考后重试。"
		s.chatWriteFailure(w, r, res, at, res.Client, model, false, bag, qmeta)
		return
	}

	// 上游 HTTP 200 但用错误信封报失败（Trae 4026/4008、豆包 710022004 等）。
	//
	// 必须在**归一之后**判定：Trae/Qoder 即使 stream=false 也回 SSE，
	// 归一前是一段事件流，看不出里面是错误帧；归一后才是标准 error 信封。
	//
	// 改造前这类响应会带着 200 状态码透传给客户端，并被计费——
	// 用户拿到「成功」但内容是错误，平台还照收钱。现在按失败处理：
	// 正确的错误码 + 可操作文案 + 不扣费。
	// 用严格结构判定（IsDefiniteErrorEnvelope），不能用带关键词的
	// ResponseIsErrorEnvelope：后者会把「正文里恰好出现 4026」的正常回复
	// 判成失败——用户问「4026 是什么意思」就会触发。
	if app.IsDefiniteErrorEnvelope(at.Body) {
		at.OK = false
		at.UpstreamCode, at.UpstreamCodeNorm = app.UpstreamCodePair(at.Body)
		// 文案由 chatWriteFailure 按归一码从登记表取（含「怎么做」），
		// 这里不另写一份，避免两处文案分叉。
		s.chatWriteFailure(w, r, res, at, res.Client, model, false, bag, qmeta)
		return
	}

	app.WriteChatResponse(w, at, isResponses, false)

	// 非流式：从响应体提取 usage 后写日志与扣费
	var up map[string]any
	var usage app.Usage
	if json.Unmarshal(at.Body, &up) == nil {
		usage = app.ExtractUsageTokens(up["usage"])
	}
	// 非流式的 finish_reason / tool_calls_count 从响应体采
	s.App.ResponseCaptureMeta(bag, string(at.Body))
	s.applyResponseState(bag, at, false, r, true, usage, nonStreamHead(at.Body), reqBody)
	qmeta.Quality = bag.Snapshot()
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

// 说明：非流式响应归一已下沉到 app.NormalizeNonStream（internal/app/response_normalize.go），
// 因为「单行可用性测试」必须与线上输出路径共用同一份归一逻辑——复制一份就必然
// 再次分叉成「线上能用、测试说不可用」。
