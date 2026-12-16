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
// pendingLogIDOf 取入口占位行 id（见 app/logging_pending.go）；res 为 nil 时返回 0。
//
// 失败路径同样要用它回填：否则「无可用源」这类在选源阶段就失败的请求，
// 会在占位行之外再插一行，日志页出现重复记录。
func pendingLogIDOf(res *app.FailoverResult) int64 {
	if res == nil {
		return 0
	}
	return res.PendingLogID
}

func ipInfoOf(res *app.FailoverResult) app.IPInfo {
	if res == nil {
		return app.IPInfo{}
	}
	return res.IPInfo
}

// logFailure 记录失败请求（失败也必须落日志，否则限流/无源在日志里完全不可见）。
// classifyErrorSource 判错误来源层：at.HTTP==0 → network，>=400 或上游错误信封 → upstream，否则 platform。
// resultOf 安全取出 res 里的上游尝试结果（res 可能为 nil）。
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
		Chars:     q.PromptChars,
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
		SessionFP:       res.SessionFP,
		SessionMsgCount: res.SessionMsgCount,
		PendingID:       pendingLogIDOf(res),
	}
	s.App.EnqueueBilling(func() { s.App.LogRequest(p) })
}

// qualityMeta 质量诊断元信息（随 finishLog 一起落库）
type qualityMeta struct {
	MessagesCount   int
	PromptChars     int // 裁剪前消息字符数（未裁剪时与 PromptCharsSent 相同）
	PromptCharsSent int
	TrimApplied     int
	TrimmedMsgCount int
	ToolsCount      int
	// Quality 诊断袋快照（模块 B/C/D/E）。nil 表示开关全关，相关列写 NULL。
	Quality map[string]any
}

// errorBodyOf 只在失败时返回上游错误体（成功返回 nil）；
// 旧实现把成功响应也写进 upstream_error，使「有值=上游报错」判读失效。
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
		Chars:     q.PromptChars,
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
		SessionFP:       res.SessionFP,
		SessionMsgCount: res.SessionMsgCount,
		PendingID:       res.PendingLogID,
	}
	// 上下文容量自动学习：成功就记下「这次发了多少字符、上游接住了」。
	// 按源内真实模型名记账（与预算/裁剪同一口径），写库放后台不阻塞响应。
	if success && res.Source != nil && q.PromptCharsSent > 0 {
		srcID := intOfAny(res.Source, "id")
		capModel := app.SourceRequestModelName(res.Source, model)
		chars := q.PromptCharsSent
		go s.App.CtxCapRecordOK(srcID, capModel, chars)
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
		// 必须与 LogRequest 同任务串行：BillingCharge 用后者返回的 logID 回写 cost；
		// 并发会让 UPDATE 早于 INSERT、静默丢 cost。队列见 app/billqueue.go。
		s.App.EnqueueBilling(func() {
			logID := s.App.LogRequest(p)
			// stream 透传：只有流式请求的消费才允许把余额扣成负数（透支口径）
			s.App.BillingCharge(res.Client, sourceID, keyID, billModel, model, usage, logID, stream)
		})
		return
	}
	s.App.EnqueueBilling(func() { s.App.LogRequest(p) })
}
