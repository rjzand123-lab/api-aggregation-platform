// 响应处理与流式转发：把上游结果成型给客户端，并在结束后写日志、扣费。
//
// 对齐 PHP v1/response-handler.php + common/proxy-stream-pipe.php：
//   - 非流式：chat 原样透传；responses / anthropic 走协议转换
//   - 流式：逐帧转发，错误帧不吐给客户端（否则客户端把 JSON 错误当 SSE 解析）
//   - 先产出响应，再写日志/扣费（PHP 用 fastcgi_finish_request 达到同样效果）
package app

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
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
//
// 兼容三种上游形状：
//   - OpenAI: usage.prompt_tokens / completion_tokens / prompt_tokens_details.cached_tokens
//   - DeepSeek: 同上，另有 prompt_cache_hit_tokens
//   - Anthropic: usage.input_tokens / output_tokens / cache_read_input_tokens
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

// StreamOutcome 流式转发结果
type StreamOutcome struct {
	WroteAny  bool // 是否已向客户端输出过内容
	Usage     Usage
	FinishRsn string
	ToolCalls int
	Err       error
	ErrMsg    string // 上游业务错误（如 Trae 的 event:error 文案）
}

// PipeStream 逐帧转发上游 SSE 到客户端
//
// 关键约束（与 PHP 一致）：
//   - 上游 4xx/5xx 的错误 body 不能吐给客户端（客户端会把它当 SSE 数据解析）
//   - 客户端断开即停止（避免白耗连接）
//   - 从 data 帧里累计 usage / finish_reason / tool_calls
func PipeStream(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, isResponses, isAnthropic bool) StreamOutcome {
	return PipeStreamProto(w, flusher, body, isResponses, isAnthropic, "", "")
}

// clientStreamConv 客户端协议出口转换器（chat SSE → responses / anthropic）
//
// 两种客户端协议共用这一个接口，是为了让流式管道不必知道具体协议。
type clientStreamConv interface {
	Feed(chunk string) string
	Finish() string
}

// PipeStreamRep 带复读熔断开关的流式转发
//
// repDetect 来自密钥级开关 client_keys.rep_detect，默认关闭：
// 误伤面不小（Markdown 表格/代码块都是合法重复），只给需要的密钥开。
func PipeStreamRep(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, isResponses, isAnthropic bool, proto, modelHint string, repCfg *RepetitionConfig) StreamOutcome {
	return pipeStream(w, flusher, body, isResponses, isAnthropic, proto, modelHint, repCfg)
}

// PipeStreamProto 带上游协议转换的流式转发（复读熔断关闭）
func PipeStreamProto(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, isResponses, isAnthropic bool, proto, modelHint string) StreamOutcome {
	return pipeStream(w, flusher, body, isResponses, isAnthropic, proto, modelHint, nil)
}

// pipeStream 流式转发实现
//
// 两层转换，顺序不能反：
//  1. 入向（上游 → chat）：proto="trae" 等私有 SSE 先翻成标准 chat 帧
//  2. 出向（chat → 客户端）：isResponses / isAnthropic 时把 chat 帧翻成目标协议
//
// 出向转换是客户端契约的一部分：Anthropic 客户端只认 content_block_delta，
// Responses 客户端只认 response.output_text.delta，收到 chat 帧会直接解析失败。
func pipeStream(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, isResponses, isAnthropic bool, proto, modelHint string, repCfg *RepetitionConfig) StreamOutcome {
	var out StreamOutcome

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	// Qoder / Gemini CLI 的 SSE 转换器按「原始字节块」工作（帧边界跨行、
	// Qoder 更是 data 里套一层字符串信封），不能用下面的按行 Scanner。
	// 这两个分支在这里直接接管整个读取循环。
	switch proto {
	case "qoder":
		return pipeQoderStream(w, flusher, body, out)
	case "gemini-cli":
		return pipeGeminiStream(w, flusher, body, modelHint, out)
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
	switch {
	case isAnthropic:
		anthConv = NewAnthropicStreamConverter(modelHint)
		toClient = anthConv
	case isResponses:
		toClient = NewResponsesStreamConverter()
	}

	// chat 客户端末帧兜底用的累加器
	var meta streamMeta
	frSeen := false

	// 复读熔断：密钥级开关 + 后台可调参数，默认不挂载
	// repCfg 为 nil 表示该密钥未开启熔断（见 RepDetectEnabled）。
	var repDet *RepetitionDetector
	if repCfg != nil {
		repDet = NewRepetitionDetector(*repCfg)
	}

	write := func(s string) {
		if s == "" {
			return
		}
		_, _ = io.WriteString(w, s)
		flusher.Flush()
		out.WroteAny = true
	}

	for sc.Scan() {
		line := sc.Text()
		if traeConv != nil {
			// Trae 转换器逐行工作，输出已是 chat 帧
			conv := traeConv.Feed(line)
			if toClient != nil {
				// 出向转换器按 "\n\n" 切帧：逐行喂并补回换行，
				// 空行自然拼成帧边界，与上游原始文本等价。
				write(toClient.Feed(conv))
			} else {
				write(conv)
			}
			continue
		}

		// 累计指标（两种客户端都要：写日志与扣费依赖它）
		if strings.HasPrefix(line, "data:") {
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload != "" && payload != "[DONE]" {
				var frame map[string]any
				if json.Unmarshal([]byte(payload), &frame) == nil {
					collectFrameMetrics(frame, &out)
				}
			}
			scan := scanChatFrames(line, &meta)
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
			// 复读检测只看正文增量（reasoning 不算，思考内容本就可能高度重复）
			if repDet != nil {
				if delta := StreamTextDelta(line); delta != "" && repDet.Feed(delta) {
					// 判定复读：先给客户端一个正常收尾，再停止转发。
					// 直接断流会让客户端卡住或报错，收尾事件必须发。
					write(toClient.Finish())
					out.FinishRsn = "repetition"
					return out
				}
			}
			write(toClient.Feed(line + "\n"))
			continue
		}
		if line == "" {
			continue
		}
		// chat 客户端只转发「完整的 data: 帧」。
		//
		// 为什么必须过滤（实测踩坑）：严格客户端（OpenAI SDK 的 SSE 解码器）
		// 遇到 data 为空的事件会执行 JSON.parse('') 并抛
		// "malformed server-sent event JSON"，整条流当场失败。而按行转发会把
		// 上游的 `data:`（空帧）、`event: x`（无 data 的事件）原样送出去，
		// 客户端必然报错——但网关这边仍是 HTTP 200、指标正常、日志无失败，
		// 表现为「服务端一切正常，客户端却报解析错误」。
		//   - `data:` 后无内容      → 丢弃（空帧，客户端无法解析）
		//   - `event:`/`id:`/`retry:` → 丢弃（chat 协议不用命名事件，单独成帧就是无 data 事件）
		//   - `:` 开头的注释行      → 原样转发（合法 SSE 注释，客户端忽略，可用作心跳保活）
		if !strings.HasPrefix(line, "data:") {
			if strings.HasPrefix(line, ":") {
				writeSSELine(w, flusher, line)
				out.WroteAny = true
			}
			continue
		}
		if strings.TrimSpace(strings.TrimPrefix(line, "data:")) == "" {
			continue
		}
		// chat 客户端：复读检测命中后先补末帧再停止，保证客户端能正常结束
		if repDet != nil {
			if delta := StreamTextDelta(line); delta != "" && repDet.Feed(delta) {
				write(ChatFinalChunk(&meta, &out.Usage))
				write("data: [DONE]\n\n")
				out.FinishRsn = "repetition"
				return out
			}
		}
		writeSSELine(w, flusher, line)
		out.WroteAny = true
	}
	if err := sc.Err(); err != nil {
		out.Err = err
	}
	if traeConv != nil {
		if toClient != nil {
			write(toClient.Feed(traeConv.Finish()))
		} else {
			write(traeConv.Finish())
		}
		if u := traeConv.Usage(); u != nil {
			out.Usage = *u
		}
		out.ErrMsg = traeConv.SSEError()
	}

	// 收尾：转换器补发各自协议的结束事件
	if toClient != nil {
		write(toClient.Finish())
		if anthConv != nil {
			if u := anthConv.Usage(); u != nil {
				out.Usage = *u
			}
			if r := anthConv.FinishReason(); r != "" {
				out.FinishRsn = r
			}
		}
	} else if !frSeen {
		// 上游直接断流（没有 [DONE]）时也给 chat 客户端补末帧
		write(ChatFinalChunk(&meta, &out.Usage))
	}
	return out
}

func writeSSELine(w http.ResponseWriter, f http.Flusher, line string) {
	_, _ = io.WriteString(w, line+"\n\n")
	f.Flush()
}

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
				if calls, ok := tc["tool_calls"].([]any); ok {
					out.ToolCalls += len(calls)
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

// WriteJSONBody 直接输出 JSON body（已确认是合法 JSON）
func WriteJSONBody(w http.ResponseWriter, code int, body []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	w.Write(body)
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
//
// 严格对齐 PHP common/responses-convert.php responses_chat_to_response()：
//   - id 用 resp_ 前缀（不是上游的 chatcmpl id）
//   - output 项带 id（msg_/rsn_ 前缀）与 status
//   - content 项带 annotations 空数组
//   - reasoning_content → 独立的 reasoning 输出项
//   - **没有** output_text 顶层字段（早期实现多加了这个，与 PHP 不一致）
//   - usage 只有三个字段（无 input_tokens_details）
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

// ChatToAnthropicResponse chat completion → Anthropic messages 响应形状
//
// 严格对齐 PHP common/anthropic-response.php chat_response_to_anthropic()：
//   - id 用 msg_ 前缀（不是上游 chatcmpl id）
//   - 必定输出 stop_sequence: null（Anthropic 客户端依赖该字段存在）
//   - usage 只在 cached>0 时附加 cache_read_input_tokens
//   - stop_reason: tool_calls/function_call→tool_use，length→max_tokens，其余→end_turn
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
		for _, tc := range tcs {
			tcm, ok := tc.(map[string]any)
			if !ok {
				continue
			}
			fn, _ := tcm["function"].(map[string]any)
			var input any = map[string]any{}
			if args := strOf(fn, "arguments"); args != "" {
				json.Unmarshal([]byte(args), &input)
			}
			blocks = append(blocks, map[string]any{
				"type":  "tool_use",
				"id":    strOf(tcm, "id"),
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

// EncodeJSONSafe 编码 JSON 并确保绝不为空（PHP 的 json_encode 失败会返回 false → 空串事故）
func EncodeJSONSafe(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		return nil, ErrEmptyJSON
	}
	return b, nil
}

// ErrEmptyJSON 编码结果异常
var ErrEmptyJSON = errEmptyJSON{}

type errEmptyJSON struct{}

func (errEmptyJSON) Error() string { return "app: JSON 编码结果为空或 null，拒绝发送" }

var _ = time.Now

// ---------------------------------------------------------------- Qoder / Gemini 流式管道

// pipeQoderStream Qoder SSE → OpenAI chat SSE（按原始块读取）
//
// 上游把 OpenAI chunk 包在 {"statusCodeValue":200,"body":"..."} 里，
// body 是字符串，所以必须按 \n\n 找帧边界并做两层解包。
func pipeQoderStream(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, out StreamOutcome) StreamOutcome {
	conv := NewQoderStreamConverter()
	buf := make([]byte, 32*1024)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if s := conv.Feed(string(buf[:n])); s != "" {
				_, _ = io.WriteString(w, s)
				flusher.Flush()
				out.WroteAny = true
			}
			if conv.SSEError() != "" {
				break
			}
		}
		if err != nil {
			if err != io.EOF {
				out.Err = err
			}
			break
		}
	}
	if conv.SSEError() != "" {
		out.ErrMsg = conv.SSEError()
	}
	return out
}

// pipeGeminiStream Gemini Code Assist SSE → OpenAI chat SSE（按原始块读取）
func pipeGeminiStream(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, modelHint string, out StreamOutcome) StreamOutcome {
	conv := NewGeminiStreamConverter(modelHint)
	buf := make([]byte, 32*1024)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if s := conv.Feed(string(buf[:n])); s != "" {
				_, _ = io.WriteString(w, s)
				flusher.Flush()
				out.WroteAny = true
			}
			if conv.SSEError() != "" {
				break
			}
		}
		if err != nil {
			if err != io.EOF {
				out.Err = err
			}
			break
		}
	}
	if conv.SSEError() != "" {
		out.ErrMsg = conv.SSEError()
		return out
	}
	if fin := conv.Finish(); fin != "" {
		_, _ = io.WriteString(w, fin)
		flusher.Flush()
		out.WroteAny = true
	}
	return out
}
