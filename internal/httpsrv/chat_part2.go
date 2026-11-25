// 本文件由 chat.go 按职责拆分而来（原文件超 200 行硬上限）。
package httpsrv

import (
	"aiapigo/internal/app"
	"encoding/json"
	"strings"
	"time"
)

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
