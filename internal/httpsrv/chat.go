// 数据面：/v1/chat/completions、/v1/responses、/v1/messages 的完整处理。
//
// 流程与 PHP v1/index.php 一致：
//
//	鉴权 → 读体 → 日限额 → 余额门 → 协议转换 → 选源 → 预处理 → 故障切换 → 输出 → 日志/计费
package httpsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"aiapigo/internal/app"
)

// handleChat /v1/chat/completions 与 /v1/responses
func (s *Server) handleChat(w http.ResponseWriter, r *http.Request, c *app.Client, isResponses bool) {
	body, err := decodeJSONBody(r)
	if err != nil {
		clientAPIError(w, "请求体必须是合法的 JSON", 400, "invalid_request_error")
		return
	}

	// 客户端日限额
	daily := intOfMap(c.Key, "daily_limit")
	if daily > 0 && s.App.ClientUsedToday(c.KeyID) >= daily {
		clientAPIError(w, "已达今日请求上限", 429, "rate_limit_exceeded")
		return
	}

	// 余额拦截门
	if gate := s.App.BillingGate(c); gate != nil {
		clientAPIError(w, gate.Message, gate.Code, gate.Type)
		return
	}

	// Responses 协议：input/instructions → messages（必须在消息校验之前）
	// 这是之前漏掉的一步：Responses API 用 input 字段，不做转换会直接 400
	if isResponses {
		body = app.ResponsesToChatRequest(body)
	}

	// 消息校验（空 messages 有 tools 时自动注入 system，否则 400）
	if msg, code, typ := app.ValidateMessages(body); code != 0 {
		clientAPIError(w, msg, code, typ)
		return
	}

	stream := false
	if v, ok := body["stream"].(bool); ok {
		stream = v
	}

	// auto 模式才允许同源换模型
	rawModel, _ := body["model"].(string)
	bare, tier := s.App.SplitModelPrefix(rawModel)
	isAuto := bare == "" || strings.EqualFold(bare, "auto")

	// 选源
	var src map[string]any
	model := bare
	if isAuto {
		picked, m := s.App.PickRandomSource(app.SelectCtx{
			KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.TierMask,
		})
		if picked == nil {
			clientAPIError(w, "没有可用的 API 源（可能全部禁用或已限流）", 503, "no_source_available")
			return
		}
		src, model = picked, m
		body["model"] = m
	} else {
		// family 模式下裸名/族前缀走源推导；其它模式走档位前缀语义
		if tier == nil && s.App.NamingMode() == "family" {
			picked, matched, code, errStr := s.App.SelectFamilyModel(bare, c.KeyType, c.UserID, &c.TierMask)
			if code != 0 {
				typ, msg := splitTypMsg(errStr)
				clientAPIError(w, msg, code, typ)
				return
			}
			src, model = picked, matched
			body["model"] = matched
		} else if tier == nil && s.App.ExposeBareModelIDs() {
			// 裸名兼容：先解析别名/目录，再做可用性守卫
			res := s.App.ResolveRequest(bare)
			model = res.Model
			if msg, gcode, gtyp := s.App.GuardError(model); gcode != 0 {
				clientAPIError(w, msg, gcode, gtyp)
				return
			}
			picked := s.App.PickSource(model, app.SelectCtx{
				KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.TierMask, TierHint: tier,
			})
			if picked == nil {
				if s.App.SourceTierBlocked(model, app.SelectCtx{
					KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.TierMask,
				}) {
					clientAPIError(w, "模型 \""+model+"\" 属于其他分类，你的密钥类型不可调用", 403, "key_type_mismatch")
					return
				}
				// 选源失败：先看是不是可用源都在冷却（源级 → key 级），给出准确状态码
				if wait := s.App.CooldownWaitScan(model, c.KeyType, c.UserID, &c.TierMask, false); wait.Seconds > 0 {
					msg, code, retry := s.App.CooldownReject(wait)
					if retry > 0 {
						w.Header().Set("Retry-After", itoa(retry))
					}
					clientAPIError(w, msg, code, "no_source_available")
					return
				}
				// key 级冷却（源级正常但该源所有密钥都在限流冷却）
				if rem := s.App.KeyCooldownWaitScan(model, c.KeyType, c.UserID, &c.TierMask); rem > 0 {
					w.Header().Set("Retry-After", itoa(rem))
					clientAPIError(w, "模型服务暂时达到上游限流，约 "+itoa(rem)+" 秒后自动恢复",
						429, "rate_limit_exceeded")
					return
				}
				msg, mcode, mtyp := s.App.RejectBareModelName(model, c.KeyType, c.UserID, &c.TierMask)
				clientAPIError(w, msg, mcode, mtyp)
				return
			}
			src = picked
			body["model"] = model
		} else {
			// 带档位前缀时（如「中等/xxx」）必须把档位作为硬约束传下去，
			// 否则无该档位源时会错误地选到别的档位（PHP 会正确返回 503）
			picked := s.App.PickSource(bare, app.SelectCtx{
				KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.TierMask, TierHint: tier,
			})
			if picked == nil {
				if s.App.SourceTierBlocked(bare, app.SelectCtx{
					KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.TierMask,
				}) {
					clientAPIError(w, "模型 \""+bare+"\" 属于其他分类，你的密钥类型不可调用", 403, "key_type_mismatch")
					return
				}
				if wait := s.App.CooldownWaitScan(bare, c.KeyType, c.UserID, &c.TierMask, false); wait.Seconds > 0 {
					msg, code, retry := s.App.CooldownReject(wait)
					if retry > 0 {
						w.Header().Set("Retry-After", itoa(retry))
					}
					clientAPIError(w, msg, code, "no_source_available")
					return
				}
				if rem := s.App.KeyCooldownWaitScan(bare, c.KeyType, c.UserID, &c.TierMask); rem > 0 {
					w.Header().Set("Retry-After", itoa(rem))
					clientAPIError(w, "模型服务暂时达到上游限流，约 "+itoa(rem)+" 秒后自动恢复",
						429, "rate_limit_exceeded")
					return
				}
				clientAPIError(w, "模型 \""+bare+"\" 没有可用的 API 源（不存在、已禁用或已限流）", 503, "no_source_available")
				return
			}
			src = picked
			body["model"] = bare
		}
	}

	// 请求预处理（tools 归一化、参数收敛、thinking 注入）
	upBody := s.App.PrepareUpstreamRequest(body, src, model, c)

	// 上下文预算（模块 A）：透明模式只告警，平衡/保护模式超预算裁剪；
	// system 本身超预算时明确 400，绝不发出去让上游静默截断。
	ctxRes := s.App.CtxApply(upBody, src, model)
	if ctxRes.Reject != "" {
		clientAPIError(w, ctxRes.Reject, 400, "context_budget_exceeded")
		return
	}
	upBody = ctxRes.Body

	// 质量诊断元信息（裁剪前后都要记，后台日志页据此判断请求规模）
	qmeta := qualityMeta{
		MessagesCount:   countMessages(upBody["messages"]),
		PromptCharsSent: sentChars(upBody),
		TrimApplied:     0,
		TrimmedMsgCount: 0,
		ToolsCount:      countTools(upBody["tools"]),
	}
	if ctxRes.TrimApplied {
		qmeta.TrimApplied = 1
		qmeta.TrimmedMsgCount = ctxRes.TrimmedCount
	}

	// 故障切换转发
	res := s.App.ProxyWithFailover(r.Context(), src, upBody, stream, model, c, tier, isAuto)

	// 输出
	if res.Result == nil {
		clientAPIError(w, "上游请求失败（无可用密钥）", 502, "upstream_error")
		return
	}
	at := res.Result

	if !at.OK {
		// 上游错误：区分「流式已开始」与「尚未开始」
		code := at.HTTP
		if code < 400 {
			code = 502
		}
		msg := at.Error
		if msg == "" {
			msg = strings.TrimSpace(string(at.Body))
		}
		if msg == "" {
			msg = "上游返回 HTTP " + itoa(code)
		}
		// 上游失败也要落日志（否则日志里看不到失败请求）
		s.logFailure(c, model, stream, code, msg, qmeta)
		writeJSON(w, code, map[string]any{
			"error": map[string]any{
				"message": msg,
				"type":    "upstream_error",
				"code":    code,
			},
		})
		return
	}

	if stream {
		if at.StreamBody == nil {
			// 上游返回 2xx 但没有流：按一次性响应处理
			app.WriteChatResponse(w, at, isResponses, false)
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
		outcome := app.PipeStreamProto(w, flusher, at.StreamBody, isResponses, false,
			strings.ToLower(strOf(res.Source, "protocol")), model)
		at.StreamBody.Close()
		s.finishLog(res, at, model, true, true, outcome.Usage, ttft, qmeta)
		return
	}

	// 非流式：部分反代上游**恒为 SSE**（即使客户端要非流式），
	// 必须先把整段事件流聚合成 chat.completion，否则会把原始私有帧直接吐给客户端。
	switch strings.ToLower(strOf(res.Source, "protocol")) {
	case "trae":
		// Trae 私有事件流：event:progress_notice / event:metadata ...
		at.Body = app.TraeCompletionFromSSE(string(at.Body), model)
	case "qoder":
		// Qoder 即使 stream=false 也回 SSE 信封
		at.Body = []byte(app.QoderCompletionFromSSE(string(at.Body)))
	case "gemini-cli":
		// Code Assist 非流式回单个 JSON（包在 response 信封里）
		at.Body = []byte(app.GeminiCompletionFromJSON(string(at.Body), model))
	case "iflow":
		// iFlow 无效 Key 实测回 HTTP 200 + 应用层错误信封；归一成 OpenAI error，
		// 避免客户端把 {"status":"434","msg":"..."} 当成正常 completion。
		if msg := app.IFlowAppError(string(at.Body)); msg != "" {
			if b, err := json.Marshal(map[string]any{
				"error": map[string]any{"message": msg, "type": "iflow_error"},
			}); err == nil {
				at.Body = b
			}
		}
	}

	app.WriteChatResponse(w, at, isResponses, false)

	// 非流式：从响应体提取 usage 后写日志与扣费
	var up map[string]any
	var usage app.Usage
	if json.Unmarshal(at.Body, &up) == nil {
		usage = app.ExtractUsageTokens(up["usage"])
	}
	s.finishLog(res, at, model, true, false, usage, -1, qmeta)
}

// logFailure 记录一次失败请求
//
// 为什么要单独做：早期只有成功路径写日志，导致「限流/无可用源」这类失败
// 在 request_logs 里完全不可见——运维时看到的是「没有请求」，而不是「请求都失败了」。
// 失败日志必须记录 status_code 与错误原因，才能判断是上游限流还是配置问题。
func (s *Server) logFailure(client *app.Client, model string, stream bool, code int, errMsg string, q qualityMeta) {
	if client == nil {
		return
	}
	p := app.LogParams{
		Client:          client,
		Source:          nil,
		SourceKey:       nil,
		Model:           model,
		Stream:          stream,
		Success:         false,
		HTTP:            code,
		MS:              0,
		TTFTMs:          -1,
		Chars:           q.PromptCharsSent,
		Error:           errMsg,
		RecvAt:          time.Now(),
		SentAt:          time.Now(),
		RespAt:          time.Now(),
		MessagesCount:   q.MessagesCount,
		PromptCharsSent: q.PromptCharsSent,
		TrimApplied:     q.TrimApplied,
		TrimmedMsgCount: q.TrimmedMsgCount,
		ToolsCount:      q.ToolsCount,
	}
	go s.App.LogRequest(p)
}

// qualityMeta 质量诊断元信息（随 finishLog 一起落库）
type qualityMeta struct {
	MessagesCount   int
	PromptCharsSent int
	TrimApplied     int
	TrimmedMsgCount int
	ToolsCount      int
}

// finishLog 写请求日志并扣费（响应已发出，失败不影响客户端）
func (s *Server) finishLog(res *app.FailoverResult, at *app.AttemptResult, model string, success, stream bool, usage app.Usage, ttft int, q qualityMeta) {
	p := app.LogParams{
		Client:          res.Client,
		Source:          res.Source,
		SourceKey:       res.SourceKey,
		Model:           model,
		Stream:          stream,
		Success:         success,
		HTTP:            at.HTTP,
		MS:              int(at.Duration.Milliseconds()),
		TTFTMs:          ttft,
		Chars:           q.PromptCharsSent,
		Error:           at.Error,
		Tokens:          usage,
		Body:            nil,
		ErrorBody:       at.Body,
		RecvAt:          res.RecvAt,
		SentAt:          at.SentAt,
		RespAt:          at.RespAt,
		MessagesCount:   q.MessagesCount,
		PromptCharsSent: q.PromptCharsSent,
		TrimApplied:     q.TrimApplied,
		TrimmedMsgCount: q.TrimmedMsgCount,
		ToolsCount:      q.ToolsCount,
	}
	if success && res.Client != nil {
		// 扣费（在日志之后，需要 request_logs.id 关联）
		go func() {
			s.App.LogRequest(p)
			s.App.BillingCharge(res.Client, intOfAny(res.Source, "id"), model, usage, 0)
		}()
		return
	}
	go s.App.LogRequest(p)
}

// handleAnthropicMessages /v1/messages（Anthropic 客户端协议）
func (s *Server) handleAnthropicMessages(w http.ResponseWriter, r *http.Request, c *app.Client) {
	body, err := decodeJSONBody(r)
	if err != nil {
		clientAPIError(w, "请求体必须是合法的 JSON", 400, "invalid_request_error")
		return
	}

	// Anthropic 请求 → chat 形状（内部统一按 chat 处理）
	chatBody := AnthropicToChat(body)

	if gate := s.App.BillingGate(c); gate != nil {
		clientAPIError(w, gate.Message, gate.Code, gate.Type)
		return
	}

	stream := false
	if v, ok := chatBody["stream"].(bool); ok {
		stream = v
	}

	rawModel, _ := chatBody["model"].(string)
	bare, tier := s.App.SplitModelPrefix(rawModel)
	isAuto := bare == "" || strings.EqualFold(bare, "auto")

	var src map[string]any
	model := bare
	if isAuto {
		picked, m := s.App.PickRandomSource(app.SelectCtx{
			KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.TierMask,
		})
		if picked == nil {
			clientAPIError(w, "没有可用的 API 源", 503, "no_source_available")
			return
		}
		src, model = picked, m
		chatBody["model"] = m
	} else {
		picked := s.App.PickSource(bare, app.SelectCtx{
			KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.TierMask,
		})
		if picked == nil {
			clientAPIError(w, "模型 \""+bare+"\" 没有可用的 API 源", 503, "no_source_available")
			return
		}
		src = picked
		chatBody["model"] = bare
	}

	upBody := s.App.PrepareUpstreamRequest(chatBody, src, model, c)
	res := s.App.ProxyWithFailover(r.Context(), src, upBody, stream, model, c, tier, isAuto)
	if res.Result == nil || !res.Result.OK {
		code := 502
		msg := "上游请求失败"
		if res.Result != nil {
			if res.Result.HTTP >= 400 {
				code = res.Result.HTTP
			}
			if res.Result.Error != "" {
				msg = res.Result.Error
			}
		}
		writeJSON(w, code, map[string]any{
			"type":  "error",
			"error": map[string]any{"type": "upstream_error", "message": msg},
		})
		return
	}
	at := res.Result
	if stream && at.StreamBody != nil {
		flusher, _ := w.(http.Flusher)
		app.PipeStreamProto(w, flusher, at.StreamBody, false, true,
			strings.ToLower(strOf(res.Source, "protocol")), model)
		at.StreamBody.Close()
		return
	}
	// 非流式：chat → anthropic 形状
	var up map[string]any
	if err := json.Unmarshal(at.Body, &up); err != nil {
		WriteJSONRaw(w, at.HTTP, at.Body)
		return
	}
	out, _ := json.Marshal(app.ChatToAnthropicResponse(up))
	WriteJSONRaw(w, http.StatusOK, out)
}

// AnthropicToChat Anthropic messages 请求 → chat 形状
func AnthropicToChat(body map[string]any) map[string]any {
	out := map[string]any{}
	if m, ok := body["model"]; ok {
		out["model"] = m
	}
	if b, ok := body["stream"]; ok {
		out["stream"] = b
	}
	if v, ok := body["max_tokens"]; ok {
		out["max_tokens"] = v
	}
	if v, ok := body["temperature"]; ok {
		out["temperature"] = v
	}
	if v, ok := body["top_p"]; ok {
		out["top_p"] = v
	}

	msgs := make([]any, 0, 8)
	// system → system 消息
	if sys := app.AnthropicSystemText(body["system"]); sys != "" {
		msgs = append(msgs, map[string]any{"role": "system", "content": sys})
	}
	if arr, ok := body["messages"].([]any); ok {
		for _, m := range arr {
			mm, ok := m.(map[string]any)
			if !ok {
				continue
			}
			role, _ := mm["role"].(string)
			msgs = append(msgs, map[string]any{
				"role":    role,
				"content": app.AnthropicTextOf(mm["content"]),
			})
		}
	}
	out["messages"] = msgs
	return out
}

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
