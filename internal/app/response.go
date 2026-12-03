// 响应处理与流式转发：把上游结果成型给客户端，并在结束后写日志、扣费。
//
// 对齐 PHP v1/response-handler.php + common/proxy-stream-pipe.php：
//   - 非流式：chat 原样透传；responses / anthropic 走协议转换
//   - 流式：逐帧转发，错误帧不吐给客户端（否则客户端把 JSON 错误当 SSE 解析）
//   - 先产出响应，再写日志/扣费（PHP 用 fastcgi_finish_request 达到同样效果）
package app

import (
	"encoding/json"
	"io"
	"net/http"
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

	// RepetitionHit 复读熔断命中的通道："" 未命中 / "content" 正文 / "reasoning" 思维链
	//
	// 供调用方（chat_write.go）写日志与给客户端说明用：
	// 正文死循环与思维链死循环是两种不同故障，排障时要知道是哪一种。
	RepetitionHit string

	// Head 本次回复正文的前若干个字符（只留判定用的开头，不累积全文）
	//
	// 用途：识别「上游把请求里最后一条 user 消息原样抄回来」这种伪成功响应
	// （见 trae_echo.go）。判定只需要正文开头那段是否与用户消息重合，
	// 因此只保留前 echoHeadLimit 个字符——复读响应可能有几万字，
	// 全文累积会白占内存且毫无必要。
	Head string
}

// echoHeadLimit 正文开头保留的字符数上限（按 rune 计，不是字节）
//
// 取 2048：远大于复读指纹（48 字符）与判定所需长度，
// 又小到即使并发上千请求也只占几 MB。
// 按 rune 而非字节：中文一个字符占 3 字节，按字节截断会切坏字符。
const echoHeadLimit = 2048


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
// repCfg 来自密钥级开关 client_keys.rep_detect，默认关闭：
// 判据再准，误伤也无法归零（某些合法输出确实会长时间重复），
// 所以只给明确需要的密钥开，由密钥所有者在自己的场景里权衡。
//
// guard 是流式透支限制器（app.StreamOverdraftGuard 的返回值），nil 表示
// 余额充足、不挂载——绝大多数请求走这条路，行为与改造前完全一致。
func PipeStreamRep(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, isResponses, isAnthropic bool, proto, modelHint string, repCfg *RunConfig, guard *StreamGuard) StreamOutcome {
	return pipeStream(w, flusher, body, isResponses, isAnthropic, proto, modelHint, repCfg, guard)
}


// PipeStreamProto 带上游协议转换的流式转发（复读熔断关闭）
func PipeStreamProto(w http.ResponseWriter, flusher http.Flusher, body io.ReadCloser, isResponses, isAnthropic bool, proto, modelHint string) StreamOutcome {
	// 不透支限制器：本入口用于后台探活/可用性测试，不涉及用户钱包
	return pipeStream(w, flusher, body, isResponses, isAnthropic, proto, modelHint, nil, nil)
}
