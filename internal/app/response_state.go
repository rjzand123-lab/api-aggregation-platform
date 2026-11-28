// 模块 E：响应完整性保障（五类状态判定）
//
// 对应 PHP common/response-state.php。
//
// 现状：只有「零输出」一个雏形，日志里分不清「上游错误信封」「网关解析失败」
// 「客户端断开」，排查全靠人工猜。本模块把状态显式化。
//
// 状态取值（写入 request_logs.response_state）：
//
//	ok                       —— 正常结束且有内容
//	empty_no_content         —— HTTP 2xx 但零字节发给客户端（可换号重试）
//	zero_usage               —— HTTP 2xx、有内容，但上游没报任何 token 用量（2026-11-27 新增）
//	upstream_error_envelope  —— HTTP 2xx 但上游用错误信封（Trae 4026/4008 等）
//	parse_failed             —— 上游有输出但网关解析失败（不重试，记录 + 明确报错）
//	client_write_failed      —— 网关正常但客户端断开（立即停止，不重试）
//	upstream_http_error      —— 上游返回 4xx/5xx
//	transport_error          —— 连接失败/超时/传输中断（http=0）
//
// 为什么需要 zero_usage 这个独立状态（2026-11-27）：
//
// Trae 渠道的实测现象——大 prompt（>25 万字符）请求 400~800ms 就返回 HTTP 200，
// 正文看起来正常，但上游的 token_usage 事件根本不发，于是 request_logs 里
// prompt_tokens/completion_tokens 双双为 0。这类请求：
//
//	· 计费为 0（BillingCharge 见 cost<=0 直接 return）→ 平台白送算力
//	· 日志看起来「成功」→ 从状态码完全看不出异常
//	· 一天实测 38 条、约 2009 万字符 → 不是偶发
//
// 之前它只能落成 ok，与真正的正常请求无法区分。现在单独标记，
// 后台可按 response_state='zero_usage' 精确筛出「跑了但没记账」的请求。
//
// 开关：response_integrity=0（默认）时不落状态列，判定逻辑本身也只在
// 被调用时才算，因此默认路径零额外开销。
package app

import (
	"encoding/json"
	"regexp"
	"strings"
)

// 响应状态常量（取值与 request_logs.response_state 的注释一致）
const (
	RespOK            = "ok"
	RespEmpty         = "empty_no_content"
	RespZeroUsage     = "zero_usage"
	RespEchoedUser    = "echoed_user_message"
	RespErrEnvelope   = "upstream_error_envelope"
	RespParseFailed   = "parse_failed"
	RespClientAbort   = "client_write_failed"
	RespHTTPError     = "upstream_http_error"
	RespTransport     = "transport_error"
)

// envelopeCodeRe 已知的反代业务错误码
//
// Trae 4026（上下文超限）/ 4008（配额用尽）/ 4011 等，
// 这些是 HTTP 200 但正文里带业务错误码的情形。
var envelopeCodeRe = regexp.MustCompile(`(^|[^0-9])(4026|4008|4011)([^0-9]|$)`)

// ResponseStateInput 判定响应状态所需的输入
type ResponseStateInput struct {
	OK        bool   // 是否判定为成功
	HTTP      int    // 上游 HTTP 状态码
	NoContent bool   // 成功但当次一个字节都没写给客户端
	Body      string // 上游原始响应体
	Error     string // 上游错误文本
	Stream    bool   // 是否流式
	// ClientAborted 客户端是否主动断开（由调用方从 request.Context() 判定）
	ClientAborted bool
	// ZeroUsage 成功、有内容，但上游没报任何 token 用量（2026-11-27）
	//
	// 判定依据由调用方给出（它才知道 usage 对象是否为空），本包只负责
	// 把它翻译成状态值。为 false 时完全不影响既有判定。
	ZeroUsage bool
	// EchoedUserMessage 成功、有内容，但正文在大段复读请求里最后一条 user 消息
	// （2026-11-27，见 trae_echo.go）
	//
	// 这类响应是伪成功：HTTP 200、有 output 事件、无 error 帧，只有正文内容
	// 异常。由调用方用 TraeEchoedUserMessage 判定后传入。
	EchoedUserMessage bool
}

// ResponseStateClassify 判定本次请求的响应状态
//
// 判定顺序与 PHP 一致，顺序本身有语义：
//   - http=0 先判（连接层失败），不能落到「2xx 解析失败」
//   - 2xx 但判失败要再区分「错误信封」与「解析失败」
//   - 客户端断开优先级最高（网关正常，是客户端走了）
//   - zero_usage 排在 empty_no_content 之后：零字节更严重（客户端什么都没拿到），
//     两者都成立时优先报零字节，避免把「空流」误标成「有内容但没记账」
func (a *App) ResponseStateClassify(in ResponseStateInput) string {
	state := RespOK
	switch {
	case in.OK:
		// 成功但当次一个字节都没写给客户端 → 零输出
		if in.NoContent {
			state = RespEmpty
		} else if in.EchoedUserMessage {
			// 复读用户消息：比 zero_usage 更严重（用户看到的是错的内容，
			// 不只是账没记上），因此排在 zero_usage 之前判定。
			state = RespEchoedUser
		} else if in.ZeroUsage {
			// 有内容但上游没报 token：账没记上，需要能被筛出来
			state = RespZeroUsage
		}
	case in.HTTP == 0:
		// 连接失败/超时/传输中断 → 传输层问题，不是解析问题
		state = RespTransport
	case in.HTTP >= 200 && in.HTTP < 300:
		// 2xx 但被判失败：上游用错误信封（200 + 业务错误码）
		if ResponseIsErrorEnvelope(in.Body, in.Error) {
			state = RespErrEnvelope
		} else {
			state = RespParseFailed
		}
	case in.HTTP >= 400:
		state = RespHTTPError
	}

	// 客户端主动断开时以客户端状态为准（网关正常但客户端断开，不重试）
	if state != RespOK && in.Stream && in.ClientAborted {
		state = RespClientAbort
	}
	return state
}

// IsDefiniteErrorEnvelope 是否「确定是错误信封」（严格结构判定）
//
// 与 ResponseIsErrorEnvelope 的区别：后者带业务码关键词匹配，
// 给**日志分类**用（误判只是标签不准）。本函数用于**决定是否判失败、
// 是否扣费**，误判代价完全不同——把正常回复判成失败会让用户拿不到内容。
//
// 因此这里只认结构，不认关键词：
//
//	有 error 键           且  没有 choices / output 键   → 是错误信封
//
// 为什么排除 choices：正常 chat.completion 一定有 choices，而错误信封没有。
// 用户问「4026 是什么意思」时，回复正文里就会出现 4026——
// 用关键词匹配会把这条正常回复判成失败，这正是必须收紧的原因。
func IsDefiniteErrorEnvelope(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil {
		return false
	}
	if _, hasErr := doc["error"]; !hasErr {
		return false
	}
	// 正常完成响应一定带 choices（chat）或 output（responses）
	if _, has := doc["choices"]; has {
		return false
	}
	if _, has := doc["output"]; has {
		return false
	}
	// 错误信封的 error 必须是非空对象/字符串
	switch v := doc["error"].(type) {
	case map[string]any:
		return len(v) > 0
	case string:
		return strings.TrimSpace(v) != ""
	}
	return false
}

// ResponseIsErrorEnvelope 是否「上游 2xx + 错误信封」
//
// 判据：正文/错误文本能解析出 error 结构，或命中已知的业务错误码字样。
func ResponseIsErrorEnvelope(body, errText string) bool {
	for _, text := range []string{body, errText} {
		if text == "" {
			continue
		}
		var j map[string]any
		if json.Unmarshal([]byte(text), &j) == nil {
			if _, has := j["error"]; has {
				return true
			}
		}
		if envelopeCodeRe.MatchString(text) {
			return true
		}
	}
	return false
}

// ResponseCaptureMeta 从非流式响应体里补采 finish_reason 与工具调用个数
//
// 流式在 scanChatFrames 里采。解析失败不抛异常：
// 这只是诊断，不能让日志逻辑影响响应。
func (a *App) ResponseCaptureMeta(q *QualityBag, chatBodyJSON string) {
	if !a.QualityLogEnabled() || chatBodyJSON == "" {
		return
	}
	var j map[string]any
	if json.Unmarshal([]byte(chatBodyJSON), &j) != nil {
		return
	}
	ch := firstChoice(j)
	if ch == nil {
		return
	}
	if fr, ok := ch["finish_reason"].(string); ok {
		q.Finish(fr)
	}
	if msg, ok := ch["message"].(map[string]any); ok {
		if tcs, ok := msg["tool_calls"].([]any); ok {
			q.ToolCalls(len(tcs))
		}
	}
}
