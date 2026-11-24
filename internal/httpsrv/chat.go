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
	// 日限额计数：检查通过后立即 +1。
	//
	// 此前这里**只检查不计数**：ClientUsedToday 读的是 rate_counters 里
	// `ckey='client:<id>'` 的行，而请求链路上没有任何地方写入这条计数
	// （RateHit 只在用户端动作节流 ThrottleFail 里调用，与 API 请求无关）。
	// 于是计数器恒为 0，daily_limit 设成任何值都不生效 —— 形同虚设。
	// 实测库中 client:* 计数器为 0 条，证实该缺陷。
	if daily > 0 {
		s.App.RateHit("client:"+itoa(c.KeyID), s.App.Now().Format("2006-01-02"))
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
			KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.EffectiveTierMask, RelayAllowed: c.RelayAllowed, ExtraTierMask: c.ExtraOnlyTierMask(),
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
			picked, matched, code, errStr := s.App.SelectFamilyModel(bare, c.KeyType, c.UserID, &c.EffectiveTierMask, c.ExtraOnlyTierMask())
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
				KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.EffectiveTierMask, RelayAllowed: c.RelayAllowed, TierHint: tier, ExtraTierMask: c.ExtraOnlyTierMask(),
			})
			if picked == nil {
				if s.App.SourceTierBlocked(model, app.SelectCtx{
					KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.EffectiveTierMask, RelayAllowed: c.RelayAllowed, ExtraTierMask: c.ExtraOnlyTierMask(),
				}) {
					clientAPIError(w, "模型 \""+model+"\" 属于其他分类，你的密钥类型不可调用", 403, "key_type_mismatch")
					return
				}
				// 选源失败：先看是不是可用源都在冷却（源级 → key 级），给出准确状态码
				if wait := s.App.CooldownWaitScan(model, c.KeyType, c.UserID, &c.EffectiveTierMask, false); wait.Seconds > 0 {
					msg, code, retry := s.App.CooldownReject(wait)
					if retry > 0 {
						w.Header().Set("Retry-After", itoa(retry))
					}
					clientAPIError(w, msg, code, cooldownErrType(code))
					return
				}
				// key 级冷却（源级正常但该源所有密钥都在限流冷却）
				if rem := s.App.KeyCooldownWaitScan(model, c.KeyType, c.UserID, &c.EffectiveTierMask); rem > 0 {
					w.Header().Set("Retry-After", itoa(rem))
					clientAPIError(w, "模型服务暂时达到上游限流，约 "+itoa(rem)+" 秒后自动恢复",
						429, "rate_limit_exceeded")
					return
				}
				msg, mcode, mtyp := s.App.RejectBareModelName(model, c.KeyType, c.UserID, &c.EffectiveTierMask)
				clientAPIError(w, msg, mcode, mtyp)
				return
			}
			src = picked
			body["model"] = model
		} else {
			// 带档位前缀时（如「中等/xxx」）必须把档位作为硬约束传下去，
			// 否则无该档位源时会错误地选到别的档位（PHP 会正确返回 503）
			picked := s.App.PickSource(bare, app.SelectCtx{
				KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.EffectiveTierMask, RelayAllowed: c.RelayAllowed, TierHint: tier, ExtraTierMask: c.ExtraOnlyTierMask(),
			})
			if picked == nil {
				if s.App.SourceTierBlocked(bare, app.SelectCtx{
					KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.EffectiveTierMask, RelayAllowed: c.RelayAllowed, ExtraTierMask: c.ExtraOnlyTierMask(),
				}) {
					clientAPIError(w, "模型 \""+bare+"\" 属于其他分类，你的密钥类型不可调用", 403, "key_type_mismatch")
					return
				}
				if wait := s.App.CooldownWaitScan(bare, c.KeyType, c.UserID, &c.EffectiveTierMask, false); wait.Seconds > 0 {
					msg, code, retry := s.App.CooldownReject(wait)
					if retry > 0 {
						w.Header().Set("Retry-After", itoa(retry))
					}
					clientAPIError(w, msg, code, cooldownErrType(code))
					return
				}
				if rem := s.App.KeyCooldownWaitScan(bare, c.KeyType, c.UserID, &c.EffectiveTierMask); rem > 0 {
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

	// 诊断袋：一次请求一个实例（不用包级变量，Go handler 是并发的）
	bag := s.App.NewQualityBag()

	// 模块 C：协议结构校验（只读，不修改请求）
	// 必须在协议归一之后、发给上游之前——此时 messages 已是 chat 形状。
	// original 传 nil 表示本就是 chat 协议，无可对比对象（responses/anthropic 已在上面转换）。
	var original map[string]any
	if isResponses {
		original = nil // 已由 ResponsesToChatRequest 转换，转换前结构不再可比
	}
	protocolRules := s.App.ProtocolValidate(body, original)
	if len(protocolRules) > 0 {
		bag.Set(map[string]any{"protocol_findings": app.FormatProtocolFindings(protocolRules)})
		// 开关置 1 时，非法 tool 配对升级为 400（客户端能自己修）
		if reject := s.App.ProtocolEnforceReject(protocolRules, body["messages"].([]any)); reject != "" {
			clientAPIError(w, reject, 400, "invalid_tool_call_structure")
			return
		}
	}

	// 模块 D：P3 参数分级拒绝（开关关闭时恒放行）
	if reason := s.App.ParamGuardRejectReason(body, src, model); reason != "" {
		clientAPIError(w, reason, 400, "unsupported_parameter")
		return
	}

	// 请求预处理（思考语义翻译、tools 归一化、参数收敛、thinking 注入）
	//
	// 返回的 Reject 非空表示「客户端思考意图与该渠道能力无法调和」，
	// 必须明确 400：宁可让客户端知道关不掉思考，也不要它以为自己关了、
	// 实际拿到思考结果（详见 thinking_intent.go）。
	upBody, thinkReject := s.App.PrepareUpstreamRequestEx(body, src, model, c)
	if thinkReject != "" {
		clientAPIError(w, thinkReject, 400, "thinking_not_supported")
		return
	}

	// 上下文预算（模块 A）：透明模式只告警，平衡/保护模式超预算裁剪；
	// system 本身超预算时明确 400，绝不发出去让上游静默截断。
	ctxRes := s.App.CtxApply(upBody, src, model)
	if ctxRes.Reject != "" {
		clientAPIError(w, ctxRes.Reject, 400, "context_budget_exceeded")
		return
	}
	upBody = ctxRes.Body

	// 模块 D：参数档案（只记录被改了哪些参数，便于事后回答「这次请求到底动了什么」）
	bag.Set(map[string]any{
		"parameter_profile": app.ParamProfile(upBody, s.App.EffectiveThinkingMode(src, model)),
	})

	// 模块 B：换源漂移检测（记录「同一密钥+同一模型短时间换了源」）。
	//
	// 注意这里**不写 upstream_model**：此刻还没发请求，src 只是初始选源，
	// 故障切换可能换到别的源，而不同源的上游模型名本就可能不同
	// （这正是别名要解决的问题）。上游模型名在拿到最终结果后按
	// 实际成功的源重算，见 resolveFinalUpstreamModel。
	s.App.ModelIdentityDriftCheck(bag, strOf(body, "model"), c.KeyID, intOfAny(src, "id"))

	// 协议入/出（写日志用：客户端协议 vs 实际发往上游的协议）
	protoIn := "chat"
	if isResponses {
		protoIn = "responses"
	}
	bag.Set(map[string]any{
		"protocol_in":  protoIn,
		"protocol_out": strings.ToLower(strOf(src, "protocol")),
	})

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
	// 会话粘性 / 密钥独占（第 14 条）：把客户端的会话标识头传下去。
	// 取不到头也没关系——app.SessionFingerprint 会用「system + 首条 user」
	// 的内容哈希兜底，同样能识别出「同一段对话」。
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

	res := s.App.ProxyWithFailover(r.Context(), src, upBody, stream, model, c, tier, isAuto,
		sessionHeaders(r))

	// 模块 B/F：按**最终成功的源**补上游真实模型名。
	// 必须在这里算：别名需要在「这个源」的上下文里才能换成真名，
	// 而故障切换后最终源可能已不是初始 src——用初始 src 算会写出
	// 「source_id=A、upstream_model=B 的模型」这种互相矛盾的日志。
	if up := app.UpstreamModelName(res.Source, model); up != "" {
		bag.Set(map[string]any{"upstream_model": truncRunes(up, 100)})
	}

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

		// 两条消息彻底分开：
		//   logMsg     完整诊断，含源名/源id/密钥id/上游真实模型名 → **只落日志**
		//   clientMsg  脱敏文案，只提客户端自己请求的模型别名      → **返回客户端**
		//
		// 之前把同一份 msg 既写日志又返回客户端，导致终端用户看到
		// 「源「moss」#77 模型 nex-n2.6-2026-11-05：上游返回 HTTP 400」——
		// 渠道商、源编号、真实模型名全泄了，而他请求的明明是别名 deepseek-flash。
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
		s.applyResponseState(bag, at, stream, r, false)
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
		return
	}

	if stream {
		if at.StreamBody == nil {
			// 上游返回 2xx 但没有流：按一次性响应处理
			app.WriteChatResponse(w, at, isResponses, false)
			s.applyResponseState(bag, at, false, r, true)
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
		s.applyResponseState(bag, at, true, r, outcome.WroteAny)
		qmeta.Quality = bag.Snapshot()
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
	// 非流式的 finish_reason / tool_calls_count 从响应体采
	s.App.ResponseCaptureMeta(bag, string(at.Body))
	s.applyResponseState(bag, at, false, r, true)
	qmeta.Quality = bag.Snapshot()
	s.finishLog(res, at, model, true, false, usage, -1, qmeta)
}

// logFailure 记录一次失败请求
//
// 为什么要单独做：早期只有成功路径写日志，导致「限流/无可用源」这类失败
// 在 request_logs 里完全不可见——运维时看到的是「没有请求」，而不是「请求都失败了」。
// 失败日志必须记录 status_code 与错误原因，才能判断是上游限流还是配置问题。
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
	p := app.LogParams{
		Client:    client,
		Source:    src,
		SourceKey: skeys,
		Model:     model,
		Stream:    stream,
		Success:   false,
		HTTP:      code,
		MS:        0,
		TTFTMs:    -1,
		Chars:     q.PromptCharsSent,
		Error:     errMsg,
		// 上游原始错误体必须落库：没有它，后台只能看到「（工具定义不被上游接受）」
		// 这种关键词猜测文案，永远不知道上游到底报了什么字段。
		Body:            reqPayload,
		ErrorBody:       errBody,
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

// upstreamRawError 从上游错误体里抽出「人可读的真实报错」，给调试模式用。
//
// 上游错误体形状各异，按优先级依次尝试：
//
//	{"error":{"message":"..."}}           OpenAI / 多数中转
//	{"detail":{"error":{"message":"…"}}}  本项目的 AMD 源（实测格式，两层嵌套）
//	{"detail":{"message":"…"}}            FastAPI 风格
//	{"error":"..."}                       简易信封
//	{"message":"..."} / {"msg":"..."}     部分国内上游
//
// 都取不到就整段返回（截断到 300 字），绝不再用关键词猜测代替真实原因。
func upstreamRawError(body []byte) string {
	s := strings.TrimSpace(string(body))
	if s == "" {
		return ""
	}
	var doc map[string]any
	if json.Unmarshal(body, &doc) == nil {
		if msg := digErrorText(doc, 0); msg != "" {
			return truncRunes(msg, 300)
		}
	}
	return truncRunes(s, 300)
}

// digErrorText 递归在错误信封里找可读文案（最多下探 3 层，防御异常深嵌）
func digErrorText(m map[string]any, depth int) string {
	if depth > 3 {
		return ""
	}
	// 先看本层的常见字段
	for _, k := range []string{"message", "msg", "detail", "reason", "error_message"} {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case string:
			if strings.TrimSpace(t) != "" {
				return t
			}
		case map[string]any:
			// detail:{error:{message}} 或 detail:{message}
			if inner := digErrorText(t, depth+1); inner != "" {
				return inner
			}
		}
	}
	// error 字段单独处理（可能是对象或字符串）
	if v, ok := m["error"]; ok && v != nil {
		switch t := v.(type) {
		case string:
			if strings.TrimSpace(t) != "" {
				return t
			}
		case map[string]any:
			if inner := digErrorText(t, depth+1); inner != "" {
				return inner
			}
		}
	}
	return ""
}

// truncRunes 按字符截断（不切坏多字节）
func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// qualityMeta 质量诊断元信息（随 finishLog 一起落库）
type qualityMeta struct {
	MessagesCount   int
	PromptCharsSent int
	TrimApplied     int
	TrimmedMsgCount int
	ToolsCount      int
	// Quality 诊断袋快照（模块 B/C/D/E）。nil 表示开关全关，相关列写 NULL。
	Quality map[string]any
}

// finishLog 写请求日志并扣费（响应已发出，失败不影响客户端）
func (s *Server) finishLog(res *app.FailoverResult, at *app.AttemptResult, model string, success, stream bool, usage app.Usage, ttft int, q qualityMeta) {
	p := app.LogParams{
		Client:    res.Client,
		Source:    res.Source,
		SourceKey: res.SourceKey,
		Model:     model,
		Stream:    stream,
		Success:   success,
		HTTP:      at.HTTP,
		MS:        int(at.Duration.Milliseconds()),
		TTFTMs:    ttft,
		Chars:     q.PromptCharsSent,
		Error:     at.Error,
		Tokens:    usage,
		// Body 是**实际发往上游**的请求体（不是客户端原始 body）：
		// 排查上游 400 时真正有用的是「我们到底发了什么」，参数收敛、
		// thinking 注入、模型改名都在这之后的 body 里。
		// 之前这里恒为 nil，payload_log 打开也拿不到请求体，只能靠猜。
		Body:            at.Payload,
		ErrorBody:       at.Body,
		RecvAt:          res.RecvAt,
		SentAt:          at.SentAt,
		RespAt:          at.RespAt,
		MessagesCount:   q.MessagesCount,
		PromptCharsSent: q.PromptCharsSent,
		TrimApplied:     q.TrimApplied,
		TrimmedMsgCount: q.TrimmedMsgCount,
		ToolsCount:      q.ToolsCount,
		Quality:         q.Quality,
	}
	if success && res.Client != nil {
		// 扣费（在日志之后，需要 request_logs.id 关联）
		// 模块 F：计费按源内真实模型名（别名只对外展示），真名无费率时回落别名费率。
		billModel := app.SourceRequestModelName(res.Source, model)
		go func() {
			s.App.LogRequest(p)
			s.App.BillingCharge(res.Client, intOfAny(res.Source, "id"), billModel, model, usage, 0)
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

	// 客户端日限额：与 handleChat 口径一致。
	// 此前 Anthropic 端点漏了这一步，同一把密钥走 /v1/messages 可以绕过
	// daily_limit —— 而 /v1/chat/completions 会拦。
	daily := intOfMap(c.Key, "daily_limit")
	if daily > 0 && s.App.ClientUsedToday(c.KeyID) >= daily {
		clientAPIError(w, "已达今日请求上限", 429, "rate_limit_exceeded")
		return
	}
	if daily > 0 {
		s.App.RateHit("client:"+itoa(c.KeyID), s.App.Now().Format("2006-01-02"))
	}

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
			KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.EffectiveTierMask, RelayAllowed: c.RelayAllowed, ExtraTierMask: c.ExtraOnlyTierMask(),
		})
		if picked == nil {
			clientAPIError(w, "没有可用的 API 源", 503, "no_source_available")
			return
		}
		src, model = picked, m
		chatBody["model"] = m
	} else {
		picked := s.App.PickSource(bare, app.SelectCtx{
			KeyType: c.KeyType, UserID: c.UserID, TierMask: &c.EffectiveTierMask, RelayAllowed: c.RelayAllowed, ExtraTierMask: c.ExtraOnlyTierMask(),
		})
		if picked == nil {
			clientAPIError(w, "模型 \""+bare+"\" 没有可用的 API 源", 503, "no_source_available")
			return
		}
		src = picked
		chatBody["model"] = bare
	}

	// 模块 C：协议结构校验（与 chat 端点一致）
	protocolRules := s.App.ProtocolValidate(chatBody, nil)
	if len(protocolRules) > 0 {
		if reject := s.App.ProtocolEnforceReject(protocolRules, chatBody["messages"].([]any)); reject != "" {
			writeJSON(w, 400, map[string]any{
				"type":  "error",
				"error": map[string]any{"type": "invalid_tool_call_structure", "message": reject},
			})
			return
		}
	}
	// 模块 D：P3 参数分级拒绝
	if reason := s.App.ParamGuardRejectReason(chatBody, src, model); reason != "" {
		writeJSON(w, 400, map[string]any{
			"type":  "error",
			"error": map[string]any{"type": "unsupported_parameter", "message": reason},
		})
		return
	}

	upBody, thinkReject := s.App.PrepareUpstreamRequestEx(chatBody, src, model, c)
	if thinkReject != "" {
		writeJSON(w, 400, map[string]any{
			"type": "error",
			"error": map[string]any{
				"type":    "invalid_request_error",
				"message": thinkReject,
			},
		})
		return
	}
	// Anthropic 端点同样传会话头：SessionFingerprint 读的是 chat 形状的
	// body（这里 upBody 已是 chat 形状，因为入口处做过 AnthropicToChat）。
	res := s.App.ProxyWithFailover(r.Context(), src, upBody, stream, model, c, tier, isAuto,
		sessionHeaders(r))
	if res.Result == nil || !res.Result.OK {
		code := 502
		// 与 handleChat 同口径：对外只给脱敏文案，内部诊断只落日志。
		// 这里原先直接把 res.Result.Error（含源名/密钥/上游真名）返回给
		// Anthropic 客户端，属于同一处信息泄露。
		msg := "上游请求失败，请稍后重试"
		if res.Result != nil {
			if res.Result.HTTP >= 400 {
				code = res.Result.HTTP
			}
			if res.Result.ClientMessage != "" {
				msg = res.Result.ClientMessage
			}
		}
		if res.Result != nil && res.Result.Error != "" {
			s.logFailure(res, c, model, stream, code, res.Result.Error, res.Result.Body, qualityMeta{})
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
		app.PipeStreamRep(w, flusher, at.StreamBody, false, true,
			strings.ToLower(strOf(res.Source, "protocol")), model, s.App.RepCfgFor(c.Key))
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

// applyResponseState 判定并记录本次请求的响应状态（模块 E）
//
// 开关 response_integrity=0（默认）时不落状态列——判定本身不产生开销，
// 但写库是纯诊断成本，默认关掉。
//
// wroteAny 表示是否真的往客户端写出过字节：流式成功但一个字节都没发，
// 说明上游给了空流，属于 empty_no_content（可换号重试）。
func (s *Server) applyResponseState(bag *app.QualityBag, at *app.AttemptResult, stream bool, r *http.Request, wroteAny bool) {
	if bag == nil || at == nil {
		return
	}
	if !s.App.QualityFlag("response_integrity") {
		return
	}
	// 客户端断开：请求上下文已取消且连接不可写
	clientAborted := r.Context().Err() != nil
	state := s.App.ResponseStateClassify(app.ResponseStateInput{
		OK:            at.OK,
		HTTP:          at.HTTP,
		NoContent:     at.NoContent || (at.OK && !wroteAny),
		Body:          string(at.Body),
		Error:         at.Error,
		Stream:        stream,
		ClientAborted: clientAborted,
	})
	bag.State(state)
}

// cooldownErrType 冷却拒绝时的 error.type：必须与 HTTP 状态码语义一致
//
// 线上观察到的矛盾（2026-11-22）：同一处逻辑可能返回 429（上游限流）或
// 503（其他冷却原因），但类型被硬编码成 "no_source_available"。
// 于是出现「HTTP 429 + type=no_source_available」这种自相矛盾的响应，
// 客户端 SDK 多数按 error.type 决定是否退避重试，类型错了就会：
//   - 该退避的不退避（把限流当「配置错误」直接失败）
//   - 该换模型的去重试（把永久性问题当临时限流）
//
// 因此按状态码给出对应类型：429 → rate_limit_exceeded，其余 → no_source_available。
func cooldownErrType(code int) string {
	if code == 429 {
		return "rate_limit_exceeded"
	}
	return "no_source_available"
}

// sessionHeaders 提取会话相关的请求头（供 app.SessionFingerprint 使用）
//
// 只取三个白名单头，不把整个 header 表传下去：一是没必要（指纹只用这几个），
// 二是避免把 Authorization 之类的敏感头带进下游缓存键的计算路径。
func sessionHeaders(r *http.Request) map[string]string {
	out := make(map[string]string, 3)
	for _, k := range []string{"X-Session-Id", "X-Conversation-Id", "X-Chat-Id"} {
		if v := strings.TrimSpace(r.Header.Get(k)); v != "" {
			out[k] = v
		}
	}
	return out
}
