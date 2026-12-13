// Anthropic 端点（/v1/messages）的错误响应与流式收尾。
//
// 从 chat_part3.go 拆出（那里 handleAnthropicMessages 已 134 行，超 50 行上限）。
// 这里的每个决定都与 chat 端点对齐，原因是之前 Anthropic 端点整段漏掉了：
//
//  1. **没有 Retry-After**：429 时不带这个头，Anthropic SDK 会立刻重试，
//     把已经限流的上游再打一遍（chat 端点早就在 chat_write.go 里设了）。
//  2. **error.type 恒为 upstream_error**：上游 429 时变成
//     「HTTP 429 + type=upstream_error」，SDK 按 type 判断时不退避。
//  3. **4xx 文案统一说「请稍后重试」**：400 参数错也让用户重试，
//     而真正该做的是改请求。方向指错，用户只会反复撞同一面墙。
//  4. **流式错误帧丢失**：PipeStreamRep 的返回值被直接丢弃，
//     上游流内报错时客户端只拿到半截内容 + 正常收尾。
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
func anthropicFail(w http.ResponseWriter, res *app.FailoverResult, model string, stream bool, c *app.Client) {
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
	// 上游排队：外层 403 会被 Anthropic SDK 当成鉴权失败（不重试），
	// 而真实语义是「等 N 秒再来」，改判 429 并带上退避秒数。
	if queueSec := queueRetryAfter(at, ""); queueSec > 0 {
		code = 429
		norm = app.CodeUpstreamQueue
		w.Header().Set("Retry-After", app.Itoa(queueSec))
		if hint := errDocHint(app.CodeUpstreamQueue); hint != "" {
			msg = "模型 " + model + " " + hint
		}
	}
	// 429 必须带 Retry-After：缺了它 Anthropic SDK 会立刻重试（同 chat 端点）
	if code == 429 {
		retry := 60
		if at != nil && at.RetryAfter > 0 {
			retry = at.RetryAfter
		}
		w.Header().Set("Retry-After", app.Itoa(retry))
	}
	// 内部诊断（at.Error）只落日志，绝不返回客户端——它含源名/密钥/上游真名。
	writeJSON(w, code, map[string]any{
		"type":  "error",
		"error": map[string]any{"type": upstreamFailType(code, norm), "message": msg},
	})
}

// anthropicAPIError Anthropic 形状的错误响应
//
// Anthropic 客户端按 "type":"error" 分派，且**不认** OpenAI 的
// {"error":{"message":..,"type":..,"code":<int>}} 形状：
// 顶层缺 type 时官方 SDK 会抛出「unexpected response shape」，
// 用户看到的是一条无法定位的解析错误，而不是我们写的原因。
//
// 改造前 /v1/messages 的前置校验（JSON 解析失败、日限额、余额门、
// 选源失败）全部走的 clientAPIError（OpenAI 形状），属于同一类问题。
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

// anthropicErrorBody Anthropic 错误响应体
//
// 用结构体而不是 map：Go 的 json.Marshal 对 map 按键名字母序输出，
// 会把 {"type":"error","error":{...}} 排成 {"error":{...},"type":"error"}。
// 语义等价，但官方 SDK 的抓包/日志对照会显得不一致，且部分严格客户端
// 按「首个键必须是 type」的假设做快速分派。结构体按声明顺序序列化。
type anthropicErrorBody struct {
	Type  string               `json:"type"`
	Error anthropicErrorDetail `json:"error"`
}

// anthropicErrorDetail Anthropic 错误详情（无数字 code 字段，与官方一致）
type anthropicErrorDetail struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

// anthropicStream 流式转发 + 失败收尾
//
// 返回 true 表示本次已判失败并写入了错误事件。
//
// 挂 *Server 方法是为了取 s.App 造透支限制器（与 chat 端点同口径）：
// 此前它是自由函数，拿不到 App 实例，于是 /v1/messages 成了唯一
// 不受流式透支限制的入口——用户换个端点就能绕过。
func (s *Server) anthropicStream(w http.ResponseWriter, res *app.FailoverResult, at *app.AttemptResult, model string, c *app.Client) bool {
	flusher, ok := w.(http.Flusher)
	if !ok {
		clientAPIError(w, "服务器不支持流式响应", 500, "internal_server_error")
		return true
	}
	// 透支限制器与 chat 端点同口径（Anthropic 端点此前漏挂会让用户
	// 换一个端点就能无限透支，与「余额门只在 chat 上生效」是同一类缺陷）。
	guard := s.App.StreamOverdraftGuard(c, intOfAny(res.Source, "id"), app.SourceRequestModelName(res.Source, model))
	out := app.PipeStreamRep(w, flusher, at.StreamBody, false, true,
		strings.ToLower(strOf(res.Source, "protocol")), model, nil, guard)
	at.StreamBody.Close()
	// 上游 2xx 但整条流零内容：与 chat 端点同口径判失败（不扣费）。
	// 这条路径此前会把空流当成功计费（零用量），客户端则拿到 200 + 空流。
	//
	// 收尾形状按「响应头有没有发出」二选一（见 streamfail_write.go）：
	// 正常情况下一个字节都没发，于是给客户端的是**真实 502 + JSON 错误信封**
	// （Anthropic 形状：{"type":"error","error":{...}}，客户端 SDK 会据此重试）。
	if streamNoContent(out) {
		at.NoContent = true
		code := 502
		writeStreamFailResult(w, out, false, true,
			"模型 "+model+" "+streamErrorMessage("", code), upstreamFailType(code, ""), code)
		s.logFailure(res, res.Client, model, true, code,
			"上游 2xx 但整条流零内容（空流 / 仅 [DONE]），已按失败处理、不扣费", at.Body, qualityMeta{})
		return true
	}
	if !streamFailed(out) {
		// 成功才计费：usage 由管道从上游末帧采集（chat 帧的 usage，
		// 或 Anthropic message_delta 的 usage，见 app.collectFrameMetrics）。
		// 上游没给 usage 时 out.Usage 为零值，与 chat 端点完全一致——
		// 那条路径也是零值照记（价格算出来是 0，但额度包照扣）。
		anthropicBill(s, res, at, model, true, out.Usage)
		return false
	}
	code := streamFailCode(at)
	reason := streamFailReason(out)
	// 额度耗尽回写账号冷却（2026-12-10）：与 chat 端点同口径，见
	// quota_fail_mark.go 的文件头说明。
	s.markQuotaCooldownFromFailure(res, reason)
	s.markQueueCooldownFromFailure(res, reason)
	// 上游排队：改判 429 + Retry-After（见 queuefail.go）。
	norm := at.UpstreamCodeNorm
	queueSec := queueRetryAfter(at, reason)
	if queueSec > 0 {
		code = 429
		norm = app.CodeUpstreamQueue
		w.Header().Set("Retry-After", app.Itoa(queueSec))
	}
	// 同上：头没发出去时给真实错误码 + JSON 信封，已发头才退回流内错误事件。
	writeStreamFailResult(w, out, false, true,
		streamErrorMessage(reason, code),
		upstreamFailType(code, norm), code)
	return true
}
