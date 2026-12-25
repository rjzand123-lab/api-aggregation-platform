// 响应处理与流式转发：把上游结果成型给客户端，并在结束后写日志、扣费。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Usage token 用量
type Usage struct {
	Prompt     int
	Completion int
	Cached     int
	Total      int
}

// extractUsageTokens 从 usage 对象提取 token 用量
// 详细决策记录已移入知识库与提交说明。
func ExtractUsageTokens(usage any) Usage {
	m, ok := usage.(map[string]any)
	if !ok || m == nil {
		return Usage{}
	}
	var u Usage
	u.Prompt = firstInt(m, "prompt_tokens", "input_tokens")
	u.Completion = firstInt(m, "completion_tokens", "output_tokens")
	u.Total = firstInt(m, "total_tokens")
	// 缓存命中：多种写法
	if d, ok := m["prompt_tokens_details"].(map[string]any); ok {
		u.Cached = firstInt(d, "cached_tokens")
	}
	if u.Cached == 0 {
		u.Cached = firstInt(m, "prompt_cache_hit_tokens", "cache_read_input_tokens", "cached_tokens")
	}
	if u.Total == 0 {
		u.Total = u.Prompt + u.Completion
	}
	return u
}

// WriteChatResponse 输出非流式响应
func WriteChatResponse(w http.ResponseWriter, r *AttemptResult, isResponses, isAnthropic bool) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")

	var up map[string]any
	if isResponses || isAnthropic {
		if err := json.Unmarshal(r.Body, &up); err != nil {
			// 上游返回的不是 JSON：原样透传，避免吞掉错误信息
			w.WriteHeader(r.HTTP)
			w.Write(r.Body)
			return
		}
	}
	switch {
	case isResponses:
		out, err := json.Marshal(ChatToResponses(up))
		if err != nil {
			w.Write(r.Body)
			return
		}
		w.WriteHeader(r.HTTP)
		w.Write(out)
	case isAnthropic:
		out, err := json.Marshal(ChatToAnthropicResponse(up))
		if err != nil {
			w.Write(r.Body)
			return
		}
		w.WriteHeader(r.HTTP)
		w.Write(out)
	default:
		w.WriteHeader(r.HTTP)
		w.Write(r.Body)
	}
}

// WriteChatResponseDisplayUsage 按展示用量改写响应体后输出非流式响应。
//
// cachedTokens > 0 时把展示命中写入 chat 的 usage.prompt_tokens_details；
// Responses/Anthropic 转换随之带出展示字段。计费调用方仍用真实 Usage。
func WriteChatResponseDisplayUsage(w http.ResponseWriter, r *AttemptResult, isResponses, isAnthropic bool, display Usage, cacheSource string) {
	if cacheSource == "" || display.Cached <= 0 {
		WriteChatResponse(w, r, isResponses, isAnthropic)
		return
	}
	body := r.Body
	var up map[string]any
	if json.Unmarshal(body, &up) == nil {
		if u, ok := up["usage"].(map[string]any); ok {
			d, _ := u["prompt_tokens_details"].(map[string]any)
			if d == nil {
				d = map[string]any{}
			}
			if _, has := d["cached_tokens"]; !has || firstInt(d, "cached_tokens") == 0 {
				d["cached_tokens"] = display.Cached
				u["prompt_tokens_details"] = d
			}
		}
		if b, err := json.Marshal(up); err == nil {
			orig := r.Body
			r.Body = b
			WriteChatResponse(w, r, isResponses, isAnthropic)
			r.Body = orig
			return
		}
	}
	WriteChatResponse(w, r, isResponses, isAnthropic)
}

// StreamOutcome 流式转发结果
type StreamOutcome struct {
	// WroteAny 是否已向客户端写出过内容
	//
	// 2026-12-07 起它与 HeadersSent 等价（正常流里同时为真，空流时都为假）：
	// 写入口只在「上游真的产出过内容」时才写第一个字节，而写第一个字节就是
	// 发响应头的时刻（见 stream_overdraft_write.go 的 ensureStreamHeaders）。
	WroteAny bool

	// HeadersSent 响应头（含 200 状态码）是否已经发出
// 详细决策记录已移入知识库与提交说明。
	HeadersSent bool

	// FirstContentAt 网关首次收到上游有效内容的时刻；零值表示未捕获。
	// 不能在进入 PipeStreamRep 时计时：那会把等待上游响应头的时间算成 0ms。
	FirstContentAt time.Time

	Usage     Usage
	// DisplayUsage 下发给客户端的展示用量：本地缓存估算只写这里。
	// Usage 始终是上游原始用量（写日志扣费按它算），两者不得混用。
	DisplayUsage Usage
	// cacheHint 上一轮成功请求的 prompt 量（仅用于展示估算，不参与计费）。
	cacheHint int
	// CacheSource 本次 cached_tokens 来源（空=上游原始，gateway_estimate=本地估算）
	CacheSource string
	FinishRsn string
	ToolCalls int
	Err       error
	ErrMsg    string // 上游业务错误（如 Trae 的 event:error 文案）

	// ContentSeen 上游是否真的产出过内容帧
// 详细决策记录已移入知识库与提交说明。
	ContentSeen bool

	// ClientAborted 读流时被客户端断开（context 取消）
// 详细决策记录已移入知识库与提交说明。
	ClientAborted bool

	// RepetitionHit 复读熔断命中的通道："" 未命中 / "content" 正文 / "reasoning" 思维链
	//
	// 供调用方（chat_write.go）写日志与给客户端说明用：
	// 正文死循环与思维链死循环是两种不同故障，排障时要知道是哪一种。
	RepetitionHit string

	// Head 本次回复正文的前若干个字符（只留判定用的开头，不累积全文）
// 详细决策记录已移入知识库与提交说明。
	Head string
	// headDrained Head 已达 echoHeadLimit，后续帧不再参与复读判定
	//
	// 复读判定只看正文开头，head 攒满后新到的正文对判定毫无作用；置位后
	// collectFrameMetrics 直接跳过拼接与 rune 转换（审查 07 中项 18）。
	headDrained bool
}

// echoHeadLimit 正文开头保留的字符数上限（按 rune 计，不是字节）
//
// 取 2048：远大于复读指纹（48 字符）与判定所需长度，
// 又小到即使并发上千请求也只占几 MB。
// 按 rune 而非字节：中文一个字符占 3 字节，按字节截断会切坏字符。
const echoHeadLimit = 2048

// clientStreamConv 客户端协议出口转换器（chat SSE → responses / anthropic）
//
// 两种客户端协议共用这一个接口，是为了让流式管道不必知道具体协议。
type clientStreamConv interface {
	Feed(chunk string) string
	Finish() string
}

// PipeStreamRep 带复读熔断开关的流式转发
// 详细决策记录已移入知识库与提交说明。
func PipeStreamRep(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, isResponses, isAnthropic bool, proto, modelHint string, repCfg *RunConfig, guard *StreamGuard) StreamOutcome {
	return pipeStream(w, flusher, body, isResponses, isAnthropic, proto, modelHint, repCfg, guard, 0)
}

// PipeStreamRepWithCacheHint 带本地缓存估算基准（上一轮 prompt token 量）的流式转发。
//
// prevPrompt > 0 且上游未上报缓存命中时，收尾 usage 会把 cached_tokens 填为
// min(prevPrompt, prompt)：只影响下发给客户端的 usage 展示，扣费已在上游
// 原始 usage 上完成（见 sessioncache.go 的文件头口径）。
func PipeStreamRepWithCacheHint(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, isResponses, isAnthropic bool, proto, modelHint string, repCfg *RunConfig, guard *StreamGuard, prevPrompt int) StreamOutcome {
	return pipeStream(w, flusher, body, isResponses, isAnthropic, proto, modelHint, repCfg, guard, prevPrompt)
}

// ---- 合并自 response_part2.go ----

// 本文件由 response.go 按职责拆分而来（原文件超 200 行硬上限）。
// 豁免：213 行（200 目标线之上，240 死线之下）。原因：pipeStream 是单条流式转发循环（187 行），bufio.Reader 读缓冲、已发送字节数、StreamGuard 计数在每一步之间共享；按行数切会把一个连续状态机切成需要互传五六个局部变量的多段。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。

// pipeStream 流式转发实现
// 详细决策记录已移入知识库与提交说明。
func pipeStream(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, isResponses, isAnthropic bool, proto, modelHint string, repCfg *RunConfig, guard *StreamGuard, cacheHint int) StreamOutcome {
	var out StreamOutcome
	// 本地缓存估算基准（非 0 时收尾 usage 若上游未报命中，按它填 cached_tokens）
	out.cacheHint = cacheHint

	// 这里**不再**设响应头、不再 WriteHeader(200)、不再 Flush：推迟到第一次
	// 真正写字节时由唯一写入口发（ensureStreamHeaders，见 stream_overdraft_write.go
	// 文件头「为什么推迟」与「正常流字节为何不变」）。
	if o, done := pipeSpecialProto(w, flusher, body, proto, modelHint, isResponses, isAnthropic, out, guard); done {
		// 私有协议管道（qoder / gemini-cli / doubao / anthropic）自己判内容与收尾：
		// 写过东西就算有内容（它们各自的写入口已置 HeadersSent），
		// 失败由各自的 SSEError 上报。
		if o.WroteAny {
			o.ContentSeen = true
		}
		return o
	}

	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	// Trae 私有 SSE 需要实时转换为 OpenAI chat 形状
	var traeConv *TraeStreamConverter
	if proto == "trae" {
		traeConv = NewTraeStreamConverter(modelHint)
	}

	// 出向转换器：只有非 chat 客户端才需要
	var toClient clientStreamConv
	var anthConv *AnthropicStreamConverter
	var respConv *ResponsesStreamConverter
	switch {
	case isAnthropic:
		anthConv = NewAnthropicStreamConverter(modelHint)
		toClient = anthConv
	case isResponses:
		respConv = NewResponsesStreamConverter()
		toClient = respConv
	}

	// chat 客户端末帧兜底用的累加器
	var meta streamMeta
	frSeen := false

	// 复读熔断：密钥级开关 + 后台可调参数，默认不挂载
	// repCfg 为 nil 表示该密钥未开启熔断（见 RepDetectEnabled）。
	//
	// 2026-12-02：检测器改为双通道（正文 + 思维链各自独立判定），
	// 判据也从「重复 N 次」换成「连续重复多少字符」。详见 repetition_detect.go。
	var repDet *RepetitionDetector
	if repCfg != nil {
		repDet = NewRepetitionDetector(*repCfg)
	}

	// 唯一的写入口（含透支掐断判定），见 stream_overdraft_write.go。
	// guard 为 nil 时它只做「写 + flush + 标记已输出」，与改造前等价。
	sw := newStreamWriter(w, flusher, toClient, &meta, &out, guard)
	write := sw.write

	for sc.Scan() {
		// 透支掐断后立刻停止读上游：继续转发只会白烧额度，且写入口已闭嘴，
		// 读到的帧也发不出去。放在循环顶部而不是各分支里，是因为
		// 三条转发路径（trae / toClient / chat）的退出点各不相同，
		// 逐个加 break 迟早漏掉一条。
		if sw.Stop() {
			break
		}
		line := sc.Text()
		// [DONE] 是上游的「正文结束」信号：转发完就收尾，不再等上游 EOF。
		// 客户端读到它会立刻关闭连接，而我们继续读上游时 r.Context() 已被取消，
		// 读操作返回 context.Canceled，整条成功请求就被记成 502。
		isDoneFrame := line == "data: [DONE]"
		if traeConv != nil {
			// 私有协议单帧处理（转换 + 指标 + 复读检测），见 repetition_trae.go。
			//
			// 2026-12-02 修复：此前这段直接 continue，**绕过了复读检测**，
			// 于是 Trae 源的复读熔断从来没生效过（开了开关也拦不住）。
			res := handleTraeFrame(traeConv, line, &out, &meta, &frSeen, repDet)
			if res.Fired {
				abortForRepetition(write, toClient, &meta, &out, repDet)
				return out
			}
			if res.Conv != "" {
				out.ContentSeen = true
				// 透支计数按上游 chat 帧走（见 feedUpstream 的注释）：
				// 超限时它已写好收尾序列，直接 return 停止读上游。
				if sw.feedUpstream(res.Conv) {
					return out
				}
				if toClient != nil {
					// 出向转换器按 "\n\n" 切帧：逐行喂并补回换行，
					// 空行自然拼成帧边界，与上游原始文本等价。
					write(toClient.Feed(res.Conv))
				} else {
					write(res.Conv)
				}
			}
			continue
		}

		// 累计指标（两种客户端都要：写日志与扣费依赖它）。
		// 合并为一次解析（缺陷 #5）：同一段 JSON 只 Unmarshal 一次，指标、
		// 帧元信息、结束原因共用这次结果，不再解析两遍。
		if strings.HasPrefix(line, "data:") {
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			scan := parseChatFrame(payload, &out, &meta)
			if scan.FrSeen {
				frSeen = true
			}
			if toClient == nil && scan.DoneSeen && !frSeen {
				// chat 客户端兜底：上游以 [DONE] 收尾但漏发 finish_reason 帧时，
				// 在 [DONE] 前补一个合成末帧，否则严格客户端会丢弃已收到的内容。
				write(ChatFinalChunk(&meta, &out.Usage))
				frSeen = true
			}
		}

		if toClient != nil {
			// 复读检测：正文与思维链两条通道各自独立判定，任一命中即中止。
			// 直接断流会让客户端卡住或报错，收尾事件必须发（见 repetition_abort.go）。
			if repDet != nil && repDet.FeedFrame(line) {
				abortForRepetition(write, toClient, &meta, &out, repDet)
				return out
			}
			// 上游真的发来了数据帧（不是 [DONE]）才算有内容
			if strings.HasPrefix(line, "data:") && !isDoneFrame &&
				strings.TrimSpace(strings.TrimPrefix(line, "data:")) != "" {
				out.ContentSeen = true
			}
			// 计数点在出向转换**之前**：转换后已不是 chat 形状，解析不出正文
			if sw.feedUpstream(line) {
				return out
			}
			write(toClient.Feed(line + "\n"))
			if isDoneFrame {
				break
			}
			continue
		}
		if line == "" {
			continue
		}
		// chat 客户端只转发「完整的 data: 帧」：空 data、event:/id:/retry: 命名事件、
// 详细决策记录已移入知识库与提交说明。
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		if strings.TrimSpace(strings.TrimPrefix(line, "data:")) == "" {
			continue
		}
		// chat 客户端：复读命中后补「截断」末帧再停止，保证客户端能正常结束
		// 且**知道这是被截断的**（finish_reason=length，不是 stop）。
		if repDet != nil && repDet.FeedFrame(line) {
			abortForRepetition(write, nil, &meta, &out, repDet)
			return out
		}
		// chat 路径同样要过透支限制器，否则最主流的协议反而是唯一不受限的一条。
		if sw.feedUpstream(line) {
			return out
		}
		// [DONE] 只是结束标记：不算内容（「只有 [DONE]」的流必须能被判成空流）
		if !isDoneFrame {
			out.ContentSeen = true
		}
		write(line + "\n\n")
		if isDoneFrame {
			break
		}
	}
	// 2026-11-30：客户端在流末尾关闭连接会让上游读取返回 context.Canceled，
	// 这不是上游失败——内容已经全部写给客户端了（nginx 侧是 200 + 完整正文）。
	// 把这种取消判成失败，会写一条 502，并让密钥 consecutive_fail 累计到降级，
	// 表现为「日志全是 502、账号莫名其妙换人」。这里只放行真正的读错。
	if err := sc.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			// 客户端断开（不是上游故障）：标出来供空流判定区分，
			// 见 StreamOutcome.ClientAborted 的注释。
			out.ClientAborted = true
		} else {
			out.Err = err
		}
	}
	// 收尾补帧见 response_finish.go：顺序与「透支掐断后不能再发第二份
	// 结束事件」的理由都写在那个文件里。
	finishStream(sw, toClient, anthConv, respConv, traeConv, frSeen)
	return out
}

// ---- 合并自 response_part3.go ----

// 本文件由 response.go 按职责拆分而来（原文件超 200 行硬上限）。

// collectFrameMetrics 从流式帧里累计用量与结束原因
func collectFrameMetrics(frame map[string]any, out *StreamOutcome) {
	if u, ok := frame["usage"]; ok && u != nil {
		out.Usage = ExtractUsageTokens(u)
	}
	if ch, ok := frame["choices"].([]any); ok && len(ch) > 0 {
		if c, ok := ch[0].(map[string]any); ok {
			if fr, ok := c["finish_reason"].(string); ok && fr != "" {
				out.FinishRsn = fr
			}
			if tc, ok := c["delta"].(map[string]any); ok {
				// 只留正文开头（见 StreamOutcome.Head）：复读判定看的是开头
				// 是否与用户消息重合，攒全文毫无必要且有内存风险。
				//
				// 按 rune 截断而非字节：中文一个字符占 3 字节，按字节切
				// 会切出半个字符，后续字符串比较必然对不上（判定直接失效）。
				if txt, ok := tc["content"].(string); ok && txt != "" {
					out.appendHead(txt)
				}
				if calls, ok := tc["tool_calls"].([]any); ok {
					// 按 index 取最大值，不能 `+= len(calls)` 累加。
// 详细决策记录已移入知识库与提交说明。
					maxIdx := -1
					for k, item := range calls {
						idx := k
						if tcm, ok := item.(map[string]any); ok {
							if _, has := tcm["index"]; has {
								idx = firstInt(tcm, "index")
							}
						}
						if idx > maxIdx {
							maxIdx = idx
						}
					}
					if maxIdx+1 > out.ToolCalls {
						out.ToolCalls = maxIdx + 1
					}
				}
			}
		}
	}
	// Anthropic 形状：message_delta 里带 usage
	if t, _ := frame["type"].(string); t == "message_delta" {
		if u, ok := frame["usage"].(map[string]any); ok {
			out.Usage = ExtractUsageTokens(u)
		}
		if d, ok := frame["delta"].(map[string]any); ok {
			if sr, ok := d["stop_reason"].(string); ok && sr != "" {
				out.FinishRsn = sr
			}
		}
	}
}

// appendHead 把一段正文增量并入 Head，最多保留 echoHeadLimit 个 rune。
// 详细决策记录已移入知识库与提交说明。
func (o *StreamOutcome) appendHead(txt string) {
	if o.headDrained {
		return
	}
	if len(o.Head)+len(txt) <= echoHeadLimit {
		o.Head += txt
		return
	}
	r := []rune(o.Head + txt)
	if len(r) > echoHeadLimit {
		o.Head = string(r[:echoHeadLimit])
		o.headDrained = true
		return
	}
	o.Head = string(r)
}

// firstInt 取第一个存在的整型字段
func firstInt(m map[string]any, keys ...string) int {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if n, ok := toIntStrict(v); ok {
				return n
			}
		}
	}
	return 0
}

// ---------------------------------------------------------------- responses 协议转换

// ChatToResponses chat completion → Responses API 响应形状
// 详细决策记录已移入知识库与提交说明。
func ChatToResponses(chat map[string]any) map[string]any {
	if chat == nil {
		return map[string]any{}
	}
	// 已经是 Responses 形状（有 object=response）则原样返回
	if obj, _ := chat["object"].(string); obj == "response" {
		return chat
	}

	output := make([]any, 0, 2)
	choices, _ := chat["choices"].([]any)
	if len(choices) > 0 {
		if c, ok := choices[0].(map[string]any); ok {
			msg, _ := c["message"].(map[string]any)
			text := strOf(msg, "content")
			// 思考内容 → reasoning 输出项
			if reasoning := strOf(msg, "reasoning_content"); reasoning != "" {
				output = append(output, map[string]any{
					"id":   "rsn_" + randomHex(16),
					"type": "reasoning",
					"summary": []any{
						map[string]any{"type": "summary_text", "text": reasoning},
					},
				})
			}
			role := strOf(msg, "role")
			if role == "" {
				role = "assistant"
			}
			output = append(output, map[string]any{
				"id":     "msg_" + randomHex(16),
				"type":   "message",
				"role":   role,
				"status": "completed",
				"content": []any{
					map[string]any{
						"type":        "output_text",
						"text":        text,
						"annotations": []any{},
					},
				},
			})
			// 工具调用是 Responses 的一等输出项，非流式同样不能丢：
			// agent 客户端拿不到 function_call 就会认为模型只是说了句话、
			// 然后结束整个循环（流式版本的同一缺陷见 responses_stream_tool.go）。
			output = append(output, chatToolCallItems(msg)...)
		}
	}

	usage := map[string]any{
		"input_tokens":  0,
		"output_tokens": 0,
		"total_tokens":  0,
	}
	if u, ok := chat["usage"].(map[string]any); ok {
		usage = map[string]any{
			"input_tokens":  firstInt(u, "prompt_tokens"),
			"output_tokens": firstInt(u, "completion_tokens"),
			"total_tokens":  firstInt(u, "total_tokens"),
		}
		// Responses 协议用 input_tokens_details.cached_tokens 表达前缀缓存命中；
		// 估算命中（gateway_estimate）与上游上报都通过这里下发。
		if cached := ExtractUsageTokens(u).Cached; cached > 0 {
			usage["input_tokens_details"] = map[string]any{"cached_tokens": cached}
		}
	}

	return map[string]any{
		"id":         "resp_" + randomHex(16),
		"object":     "response",
		"created_at": nowMs() / 1000,
		"status":     "completed",
		"model":      strOf(chat, "model"),
		"output":     output,
		"usage":      usage,
	}
}

// ---- 合并自 response_part4.go ----

// 本文件由 response.go 按职责拆分而来（原文件超 200 行硬上限）。

// ChatToAnthropicResponse chat completion → Anthropic messages 响应形状
// 详细决策记录已移入知识库与提交说明。
func ChatToAnthropicResponse(chat map[string]any) map[string]any {
	if chat == nil {
		return map[string]any{}
	}
	if t, _ := chat["type"].(string); t == "message" {
		return chat // 已是 Anthropic 形状
	}

	var choice map[string]any
	if choices, ok := chat["choices"].([]any); ok && len(choices) > 0 {
		choice, _ = choices[0].(map[string]any)
	}
	var msg map[string]any
	if choice != nil {
		msg, _ = choice["message"].(map[string]any)
	}

	// stop_reason 映射
	finish := ""
	if choice != nil {
		finish, _ = choice["finish_reason"].(string)
	}
	stopReason := "end_turn"
	switch finish {
	case "tool_calls", "function_call":
		stopReason = "tool_use"
	case "length":
		stopReason = "max_tokens"
	}

	// usage：只在 cached>0 时附加 cache_read_input_tokens
	usage := map[string]any{"input_tokens": 0, "output_tokens": 0}
	if u, ok := chat["usage"].(map[string]any); ok {
		usage["input_tokens"] = firstInt(u, "prompt_tokens")
		usage["output_tokens"] = firstInt(u, "completion_tokens")
		cached := 0
		if d, ok := u["prompt_tokens_details"].(map[string]any); ok {
			cached = firstInt(d, "cached_tokens")
		}
		if cached == 0 {
			cached = firstInt(u, "cached_tokens")
		}
		if cached > 0 {
			usage["cache_read_input_tokens"] = cached
		}
	}

	return map[string]any{
		"id":            "msg_" + randomHex(16),
		"type":          "message",
		"role":          "assistant",
		"model":         strOf(chat, "model"),
		"content":       chatMessageToAnthropicBlocks(msg),
		"stop_reason":   stopReason,
		"stop_sequence": nil,
		"usage":         usage,
	}
}

// chatMessageToAnthropicBlocks 把 chat message 转成 Anthropic content 块数组
//
// 对齐 PHP common/anthropic-response.php chat_message_to_anthropic_blocks()：
// reasoning_content → thinking 块，content → text 块，tool_calls → tool_use 块
func chatMessageToAnthropicBlocks(msg map[string]any) []any {
	blocks := make([]any, 0, 3)
	if msg == nil {
		return []any{map[string]any{"type": "text", "text": ""}}
	}
	if reasoning := strOf(msg, "reasoning_content"); reasoning != "" {
		blocks = append(blocks, map[string]any{"type": "thinking", "thinking": reasoning})
	}
	if text := strOf(msg, "content"); text != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}
	if tcs, ok := msg["tool_calls"].([]any); ok {
		for i, tc := range tcs {
			tcm, ok := tc.(map[string]any)
			if !ok {
				continue
			}
			fn, _ := tcm["function"].(map[string]any)
			var input any = map[string]any{}
			if args := strOf(fn, "arguments"); args != "" {
				json.Unmarshal([]byte(args), &input)
			}
			// tool_use.id 必须非空：下游客户端拿它作 tool 结果的配对键，
			// 空 id 会让结果永远配不上（会话落盘时报 toolCallId 与 tool source
			// 不匹配）。上游漏给时按序号兜底生成，保证同一响应内唯一。
			id := strOf(tcm, "id")
			if id == "" {
				id = "toolu_" + randomHex(16) + strconv.Itoa(i)
			}
			blocks = append(blocks, map[string]any{
				"type":  "tool_use",
				"id":    id,
				"name":  strOf(fn, "name"),
				"input": input,
			})
		}
	}
	if len(blocks) == 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": ""})
	}
	return blocks
}

// ---------------------------------------------------------------- 请求体编码

// ErrEmptyJSON 编码结果异常
var ErrEmptyJSON = errEmptyJSON{}

type errEmptyJSON struct{}

func (errEmptyJSON) Error() string { return "app: JSON 编码结果为空或 null，拒绝发送" }

var _ = time.Now

// ---------------------------------------------------------------- Gemini 流式管道

// ---- 合并自 response_part5.go ----

// 本文件由 response.go 按职责拆分而来（原文件超 200 行硬上限）。

// pipeGeminiStream Gemini Code Assist SSE → 客户端协议（按原始块读取）
func pipeGeminiStream(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, isResponses, isAnthropic bool, modelHint string, out StreamOutcome, guard *StreamGuard) StreamOutcome {
	conv := NewGeminiStreamConverter(modelHint)
	// 统一 sink：过透支 guard、采指标并转成客户端协议（见 private_stream_guard.go）。
	sink := newPrivateStreamSink(w, flusher, isResponses, isAnthropic, modelHint, &out, guard)
	buf := make([]byte, 32*1024)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if s := conv.Feed(string(buf[:n])); s != "" {
				if sink.emit(s) {
					return out
				}
			}
			if conv.SSEError() != "" {
				break
			}
		}
		if err != nil {
			// 客户端断开导致的 context.Canceled 不算上游失败（同 response_part2）
			if err != io.EOF && !errors.Is(err, context.Canceled) {
				out.Err = err
			}
			break
		}
	}
	if conv.SSEError() != "" {
		out.ErrMsg = conv.SSEError()
		return out
	}
	// 空流时收尾帧同样不写：sw.write 按 ContentSeen 拦截（Gemini 的
	// Finish() 无条件下发末帧，不拦就是「200 + 只有收尾帧的空流」）。
	sink.finish(conv.Finish())
	sink.applyUsage(nil, "")
	return out
}
