// Anthropic 端点（/v1/messages）的错误响应与流式收尾，口径与 chat 端点对齐：
// 429 带 Retry-After、error.type 按上游码归一、4xx 文案指向改请求、流内错误不丢。
package httpsrv

import (
	"net/http"
	"strings"

	"aiapigo/internal/app"
)

// anthropicFail 上游失败时的 Anthropic 形状错误响应
//
// Anthropic 的错误体形状与 OpenAI 不同：顶层有 "type":"error"，
// 错误详情在 error 里（type + message），没有数字 code 字段。
func (s *Server) anthropicFail(w http.ResponseWriter, res *app.FailoverResult, model string, stream bool, c *app.Client) {
	code := 502
	msg := "上游请求失败，请稍后重试"
	norm := ""
	var at *app.AttemptResult
	if res != nil && res.Result != nil {
		at = res.Result
		norm = at.UpstreamCodeNorm
		if at.HTTP >= 400 {
			code = at.HTTP
		}
		if at.ClientMessage != "" {
			msg = at.ClientMessage
		}
	}
	// 排队/限流：外层 403/502 会被 SDK 当成鉴权失败或立刻重试，改判 429 + Retry-After。
	queueSec := queueRetryAfter(at, "")
	rateSec := rateLimitRetryAfter(at, "", norm)
	if queueSec > 0 {
		code = 429
		norm = app.CodeUpstreamQueue
		w.Header().Set("Retry-After", app.Itoa(queueSec))
		if hint := errDocHint(app.CodeUpstreamQueue); hint != "" {
			msg = "模型 " + model + " " + hint
		}
	} else if rateSec > 0 {
		code = 429
		norm = app.CodeUpstreamRateLimit
		w.Header().Set("Retry-After", app.Itoa(rateSec))
		if hint := errDocHint(app.CodeUpstreamRateLimit); hint != "" {
			msg = "模型 " + model + " " + hint
		}
		s.markRateLimitCooldownFromFailure(res, quotaFailureText(at))
	}
	// 429 必须带 Retry-After：缺了它 Anthropic SDK 会立刻重试（同 chat 端点）
	if code == 429 && queueSec <= 0 && rateSec <= 0 {
		retry := 60
		if at != nil && at.RetryAfter > 0 {
			retry = at.RetryAfter
		}
		w.Header().Set("Retry-After", app.Itoa(retry))
	}
	// 内部诊断（at.Error）只落日志，绝不返回客户端——它含源名/密钥/上游真名。
	if writePreludeStreamError(w, false, true, msg, upstreamFailType(code, norm), code) {
		return
	}
	writeJSON(w, code, map[string]any{
		"type":  "error",
		"error": map[string]any{"type": upstreamFailType(code, norm), "message": msg},
	})
}

// anthropicAPIError Anthropic 形状的错误响应：客户端按顶层 type 分派，
// 不认 OpenAI 的 error 信封形状。
func anthropicAPIError(w http.ResponseWriter, code int, msg, typ string) {
	if typ == "" {
		typ = errorTypeForStatus(code)
	}
	if code == 429 {
		if w.Header().Get("Retry-After") == "" {
			w.Header().Set("Retry-After", "60")
		}
	}
	writeJSON(w, code, anthropicErrorBody{Type: "error", Error: anthropicErrorDetail{Type: typ, Message: msg}})
}

// anthropicErrorBody 用结构体而非 map：保证 type 键排在前面（map 会按字母序输出）。
type anthropicErrorBody struct {
	Type  string               `json:"type"`
	Error anthropicErrorDetail `json:"error"`
}

// anthropicErrorDetail Anthropic 错误详情（无数字 code 字段，与官方一致）
type anthropicErrorDetail struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

// anthropicStream 流式转发 + 失败收尾；返回 true 表示已判失败并写入错误事件。
// 挂 *Server 是为了取 s.App 造透支限制器，否则换到 /v1/messages 就能绕过限额。
func (s *Server) anthropicStream(w http.ResponseWriter, res *app.FailoverResult, at *app.AttemptResult, model string, c *app.Client, bag *app.QualityBag, qmeta qualityMeta) bool {
	flusher, ok := w.(http.Flusher)
	if !ok {
		clientAPIError(w, "服务器不支持流式响应", 500, "internal_server_error")
		return true
	}
	// 透支限制器与 chat 端点同口径（Anthropic 端点此前漏挂会让用户
	// 换一个端点就能无限透支，与「余额门只在 chat 上生效」是同一类缺陷）。
	guard := s.App.StreamOverdraftGuard(c, intOfAny(res.Source, "id"), s.App.CapabilityModelNameFor(res.Source, model))
	// 本地缓存估算基准：同会话上一轮成功请求的 prompt 量（仅用于收尾 usage 展示）
	prevPrompt := 0
	if c != nil {
		prevPrompt = s.App.SessionCacheHint(c.KeyID, res.SessionFP)
	}
	out := app.PipeStreamRepWithCacheHint(w, flusher, at.StreamBody, false, true,
		strings.ToLower(strOf(res.Source, "protocol")), model, nil, guard, prevPrompt)
	at.StreamBody.Close()
	// 诊断袋：流式结束原因与工具调用数（与 chat 的 chatWriteStream 同口径）
	if bag != nil {
		if out.FinishRsn != "" {
			bag.Finish(out.FinishRsn)
		}
		if out.ToolCalls > 0 {
			bag.ToolCalls(out.ToolCalls)
		}
	}
	// 上游 2xx 但整条流零内容：判失败不扣费；收尾按「响应头是否已发出」二选一
	// （见 streamfail_write.go），未发出则回真实 502 + Anthropic JSON 错误信封。
	if streamNoContent(out) {
		at.NoContent = true
		code := 502
		writeStreamFailResult(w, out, false, true,
			"模型 "+model+" "+streamErrorMessage("", code), upstreamFailType(code, ""), code)
		if bag != nil {
			qmeta.Quality = bag.Snapshot()
		}
		s.logFailure(res, res.Client, model, true, code,
			"上游 2xx 但整条流零内容（空流 / 仅 [DONE]），已按失败处理、不扣费", at.Body, qmeta)
		return true
	}
	if !streamFailed(out) {
		// 成功才计费：usage 由管道从上游末帧采集（chat 帧的 usage，
		// 或 Anthropic message_delta 的 usage，见 app.collectFrameMetrics）。
		// 上游没给 usage 时 out.Usage 为零值，与 chat 端点完全一致——
		// 那条路径也是零值照记（价格算出来是 0，但额度包照扣）。
		if bag != nil {
			qmeta.Quality = bag.Snapshot()
		}
		qmeta.SessionCacheSource = out.CacheSource
		anthropicBill(s, res, at, model, true, out.Usage, qmeta)
		return false
	}
	code := streamFailCode(at)
	reason := streamFailReason(out)
	norm := at.UpstreamCodeNorm
	queueSec := queueRetryAfter(at, reason)
	rateSec := rateLimitRetryAfter(at, reason, norm)
	if queueSec > 0 {
		code = 429
		norm = app.CodeUpstreamQueue
		w.Header().Set("Retry-After", app.Itoa(queueSec))
	} else if rateSec > 0 {
		code = 429
		norm = app.CodeUpstreamRateLimit
		w.Header().Set("Retry-After", app.Itoa(rateSec))
	}
	// 排队/限流/额度耗尽都发生在 200 + 流内错误帧里，按文案补记账号冷却（限流优先）。
	if rateSec > 0 {
		s.markRateLimitCooldownFromFailure(res, reason)
	} else {
		s.markQuotaCooldownFromFailure(res, reason)
		s.markQueueCooldownFromFailure(res, reason)
	}
	// 同上：头没发出去时给真实错误码 + JSON 信封，已发头才退回流内错误事件。
	writeStreamFailResult(w, out, false, true,
		streamErrorMessage(reason, code),
		upstreamFailType(code, norm), code)
	return true
}
