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
	"time"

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
	// 全密钥不可用/限流：必须带 Retry-After，客户端 SDK 据此退避。
	// 此前只有「选源阶段就失败」的路径设了这个头，走到 failover 失败返回
	// 的 429 没有头，SDK 会立刻重试 → 把已经限流的上游再打一遍。
	if code == 429 {
		retry := at.RetryAfter
		if retry < 1 {
			retry = 60
		}
		w.Header().Set("Retry-After", itoa(retry))
	}

	logMsg := at.Error
	if logMsg == "" {
		logMsg = strings.TrimSpace(string(at.Body))
	}
	if logMsg == "" {
		logMsg = "上游返回 HTTP " + itoa(code)
	}
	// 上游真实报错原文只写日志（调试开关打开时），不再拼进客户端可见文案。
	// 管理员排查要的正是这段原文，而它对终端用户毫无用处、只会泄露内部细节。
	if DebugEnabled() {
		if raw := upstreamRawError(at.Body); raw != "" {
			logMsg += "｜上游原文：" + raw
		}
	}

	clientMsg := at.ClientMessage
	if clientMsg == "" {
		clientMsg = "上游请求失败，请稍后重试"
	}

	// 模块 E：响应状态（失败路径）
	s.applyResponseState(bag, at, stream, r, false, app.Usage{}, "", nil)
	qmeta.Quality = bag.Snapshot()
	// 上游失败也要落日志（否则日志里看不到失败请求）
	s.logFailure(res, c, model, stream, code, logMsg, at.Body, qmeta)
	writeJSON(w, code, map[string]any{
		"error": map[string]any{
			"message": clientMsg,
			"type":    "upstream_error",
			"code":    code,
		},
	})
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
	start := time.Now()
	ttft := int(time.Since(start).Milliseconds())
	outcome := app.PipeStreamRep(w, flusher, at.StreamBody, isResponses, false,
		strings.ToLower(strOf(res.Source, "protocol")), model, s.App.RepCfgFor(c.Key))
	at.StreamBody.Close()
	// 流式的 finish_reason / tool_calls_count 由转换器采集
	if outcome.FinishRsn != "" {
		bag.Finish(outcome.FinishRsn)
	}
	if outcome.ToolCalls > 0 {
		bag.ToolCalls(outcome.ToolCalls)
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

