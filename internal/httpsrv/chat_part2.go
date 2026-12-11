// 本文件由 chat.go 按职责拆分而来（原文件超 200 行硬上限）。
// 豁免：226 行（200 目标线之上，240 死线之下）。原因：resultOf / classifyErrorSource / ipInfoOf / logFailure / errorBodyOf / finishLog 是同一次请求写同一条 request_logs 记录的分步实现（取结果→判来源→写行→取错误体→收尾），拆开要把 res/at/q 三个中间结构一路传参。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。
package httpsrv

import (
	"aiapigo/internal/app"
	"time"
)

// ipInfoOf 从故障转移结果里取请求来源 IP 快照（取不到时返回零值）
//
// 为什么要从 res 取而不是再读 r：日志在**响应发出之后**才写，而
// res 是整条链路（含切源重试）唯一的共同载体；把快照挂在那里，
// 四条输出路径（chat 失败/流式/非流式、Anthropic）就不必各自解析一遍头。
func ipInfoOf(res *app.FailoverResult) app.IPInfo {
	if res == nil {
		return app.IPInfo{}
	}
	return res.IPInfo
}

// logFailure 记录一次失败请求
//
// 为什么要单独做：早期只有成功路径写日志，导致「限流/无可用源」这类失败
// 在 request_logs 里完全不可见——运维时看到的是「没有请求」，而不是「请求都失败了」。
// 失败日志必须记录 status_code 与错误原因，才能判断是上游限流还是配置问题。
// classifyErrorSource 判定这次失败发生在哪一层，用于日志的「来源」列
//
// 为什么要单独判定而不是看状态码：502 有两种来源——
//
//	· 上游真的回了 502（透传）→ upstream
//	· 我们没拿到任何 HTTP 响应（连接失败/客户端断开）→ network
//
// 而 429 同样有两种：
//
//	· 上游限流，我们把它的 429 透传 → upstream
//	· 本站冷却/无源，自己写的 429 → platform
//
// 判据是 at.HTTP：它记录**上游实际返回的状态码**，没有响应时为 0。
// 注意不能直接用 code（对外状态码）——chatWriteFailure 里 code<400 会被
// 改写成 502，那时 code 已不是上游的真实状态。
// resultOf 安全取出 res 里的上游尝试结果（res 可能为 nil）
func resultOf(res *app.FailoverResult) *app.AttemptResult {
	if res == nil {
		return nil
	}
	return res.Result
}

func classifyErrorSource(at *app.AttemptResult, code int) string {
	if at == nil {
		// 没有尝试记录：选源阶段就失败了（无可用源/全部冷却）→ 本站产生
		return app.ErrSourcePlatform
	}
	if at.HTTP == 0 {
		// 上游没给状态码：连接失败、超时，或客户端主动断开
		return app.ErrSourceNetwork
	}
	if at.HTTP >= 400 {
		// 上游确实返回了错误码，我们透传 → 上游来源
		return app.ErrSourceUpstream
	}
	// 上游 2xx 但报错（业务错误信封 / 流内错误帧）：错误是上游给的，
	// 不是本站拒绝。判成 platform 会让后台「失败来源」统计把上游问题
	// 记到本站头上，排查时先查自己的配置，方向就错了。
	if at.UpstreamCodeNorm != "" || at.UpstreamCode != "" {
		return app.ErrSourceUpstream
	}
	// 上游成功但后续环节失败（如流式解析），归为本站
	_ = code
	return app.ErrSourcePlatform
}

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
	// 失败也要记真实耗时：此前 MS 写死 0，日志页全是「0ms」，
	// 看起来像「请求立刻失败」，掩盖了它其实是流末尾才出的事。
	recvAt := time.Now()
	if res != nil && !res.RecvAt.IsZero() {
		recvAt = res.RecvAt
	}
	ms := int(time.Since(recvAt).Milliseconds())
	if ms < 0 {
		ms = 0
	}
	p := app.LogParams{
		Client:    client,
		Source:    src,
		SourceKey: skeys,
		Model:     model,
		Stream:    stream,
		Success:   false,
		HTTP:      code,
		MS:        ms,
		TTFTMs:    -1,
		Chars:     q.PromptCharsSent,
		Error:     errMsg,
		// 上游原始错误体必须落库：没有它，后台只能看到「（工具定义不被上游接受）」
		// 这种关键词猜测文案，永远不知道上游到底报了什么字段。
		Body:            reqPayload,
		ErrorBody:       errBody,
		RecvAt:          recvAt,
		SentAt:          recvAt,
		RespAt:          time.Now(),
		MessagesCount:   q.MessagesCount,
		PromptCharsSent: q.PromptCharsSent,
		TrimApplied:     q.TrimApplied,
		TrimmedMsgCount: q.TrimmedMsgCount,
		ToolsCount:      q.ToolsCount,
		ErrorSource:     classifyErrorSource(resultOf(res), code),
		IPInfo:          ipInfoOf(res),
	}
	s.App.EnqueueBilling(func() { s.App.LogRequest(p) })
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

// errorBodyOf 决定「上游错误体」字段该不该写
//
// 2026-11-27 修复（字段语义错位）：此前 finishLog 无条件把 at.Body 写进
// ErrorBody，而 at.Body 是**上游响应体**——成功时它就是正常的
// chat.completion（含 tool_calls、usage）。于是每一次成功请求的
// request_logs.upstream_error / payload 文件里的 "upstream_error" 都塞着
// 一段合法响应，排查时极易误读成「上游报错了」。
//
// 实测后果：payload 文件里 36 条「upstream_error」解压后全是成功的
// tool_calls 响应（finish_reason=tool_calls、usage 正常），据此一度误判
// 「工具调用被吞」。真正该记的只有失败时的错误体。
//
// 成功时返回 nil：PayloadWrite 会跳过该字段，日志里 upstream_error 为 NULL，
// 「有值 = 上游真的报错了」这条判读规则才成立。
func errorBodyOf(success bool, at *app.AttemptResult) []byte {
	if success || at == nil {
		return nil
	}
	return at.Body
}

// finishLog 写请求日志并扣费（响应已发出，失败不影响客户端）
func (s *Server) finishLog(res *app.FailoverResult, at *app.AttemptResult, model string, success, stream bool, usage app.Usage, ttft int, q qualityMeta) {
	// response_ms 记录到完整流结束；at.Duration 只到响应头，不能代表回答耗时。
	ms := int(at.Duration.Milliseconds())
	if !at.SentAt.IsZero() {
		ms = int(time.Since(at.SentAt).Milliseconds())
	}
	p := app.LogParams{
		Client:    res.Client,
		Source:    res.Source,
		SourceKey: res.SourceKey,
		Model:     model,
		Stream:    stream,
		Success:   success,
		HTTP:      at.HTTP,
		MS:        ms,
		TTFTMs:    ttft,
		Chars:     q.PromptCharsSent,
		Error:     at.Error,
		Tokens:    usage,
		// Body 是**实际发往上游**的请求体（不是客户端原始 body）：
		// 排查上游 400 时真正有用的是「我们到底发了什么」，参数收敛、
		// thinking 注入、模型改名都在这之后的 body 里。
		// 之前这里恒为 nil，payload_log 打开也拿不到请求体，只能靠猜。
		Body:            at.Payload,
		ErrorBody:       errorBodyOf(success, at),
		RecvAt:          res.RecvAt,
		SentAt:          at.SentAt,
		RespAt:          at.RespAt,
		MessagesCount:   q.MessagesCount,
		PromptCharsSent: q.PromptCharsSent,
		TrimApplied:     q.TrimApplied,
		TrimmedMsgCount: q.TrimmedMsgCount,
		ToolsCount:      q.ToolsCount,
		Quality:         q.Quality,
		IPInfo:          ipInfoOf(res),
	}
	if success && res.Client != nil {
		// 扣费（在日志之后，需要 request_logs.id 关联）
		// 模块 F：计费按源内真实模型名（别名只对外展示），真名无费率时回落别名费率。
		billModel := app.SourceRequestModelName(res.Source, model)
		sourceID := intOfAny(res.Source, "id")
		// sourceKeyID 用于判定「是否用了贡献者自己的上游账号」——
		// 用到则只收平台服务费（×0.1）且不扣额度包 token
		keyID := 0
		if res.SourceKey != nil {
			keyID = intOfAny(res.SourceKey, "id")
		}
		// **必须在同一个 goroutine 内串行**：BillingCharge 要用 logID
		// 回写 request_logs.cost，而 logID 由 LogRequest 的 INSERT 产生。
		// 若两者并发，UPDATE 可能跑在 INSERT 之前 → 影响 0 行 → cost 静默丢失
		// （这正是 cost 一直是 0 的第二个成因，见 app/logging_cost.go）。
		// 走有界队列（见 app/billqueue.go）：固定 worker 串行执行，队列满时
		// 回压阻塞而不丢弃；进程退出前 main 会 CloseBillingQueue 等它落库。
		// **仍必须同任务串行**：BillingCharge 依赖 LogRequest 产生的 logID。
		s.App.EnqueueBilling(func() {
			logID := s.App.LogRequest(p)
			// stream 透传：只有流式请求的消费才允许把余额扣成负数（透支口径）
			s.App.BillingCharge(res.Client, sourceID, keyID, billModel, model, usage, logID, stream)
		})
		return
	}
	s.App.EnqueueBilling(func() { s.App.LogRequest(p) })
}
