// 请求日志行的列值与列顺序：INSERT 与 UPDATE 共用这一份。
//
// 两条 SQL 各写一份字段清单时，加列漏改一边不会报错，只会静默写错列。
package app

import "time"

// logRowCols 请求日志可写列的固定顺序（唯一来源）
//
// 顺序改变会同时影响两条 SQL，因此只能整体调整，不能只改一处。
var logRowCols = []string{
	"client_key_id", "source_id", "source_key_id", "source_key_note",
	"model", "stream", "status", "status_code", "response_ms", "ttft_ms",
	"prompt_chars", "error_message", "prompt_tokens", "completion_tokens",
	"cached_tokens", "request_body", "upstream_error", "requested_at",
	"messages_count", "prompt_chars_sent", "trim_applied", "trimmed_messages_count",
	"tools_count", "recv_at", "sent_at", "resp_at", "payload_path",
	"upstream_model", "tool_calls_count", "finish_reason", "protocol_in",
	"protocol_out", "model_identity_changed", "identity_change_reason",
	"parameter_profile", "reasoning_content_stripped", "protocol_findings",
	"response_state", "error_source", "is_admin_test",
	"client_ip", "client_ip_direct", "client_ip_forwarded",
	"session_fp", "session_msg_count",
}

// logOptCols 迁移新增的可选列开关：缺列时退回基础列清单。
type logOptCols struct {
	requestID          bool
	capabilitySnapshot bool
	upstreamVersion    bool
	dispatchDecisionID bool
	sessionID          bool
	dispatchStrategy   bool
	// 阶段 5 上下文/思考诊断列（缺列时省略，空值写 NULL）
	estPrompt         bool
	estCompletion     bool
	estEstimatorID    bool
	thinkingSpec      bool
	thinkingDowngrade bool
	contextTrim       bool
	contextBudget     bool
	sessionCache      bool
	// 阶段 8 可观测性指标列（缺列时省略）
	protocol           bool
	upstreamStatus     bool
	retryCount         bool
	errorReason        bool
	concurrencyAtStart bool
}

// logRowColsFor 带可选列的列清单（顺序与 logRowVals 的追加顺序一致）。
func logRowColsFor(opt logOptCols) []string {
	cols := append([]string{}, logRowCols...)
	if opt.requestID {
		cols = append(cols, "request_id")
	}
	if opt.capabilitySnapshot {
		cols = append(cols, "capability_snapshot_id")
	}
	if opt.upstreamVersion {
		cols = append(cols, "upstream_model_version")
	}
	if opt.dispatchDecisionID {
		cols = append(cols, "dispatch_decision_id")
	}
	if opt.sessionID {
		cols = append(cols, "session_id")
	}
	if opt.dispatchStrategy {
		cols = append(cols, "dispatch_strategy")
	}
	if opt.estPrompt {
		cols = append(cols, "est_prompt_tokens")
	}
	if opt.estCompletion {
		cols = append(cols, "est_completion_tokens")
	}
	if opt.estEstimatorID {
		cols = append(cols, "est_estimator_id")
	}
	if opt.thinkingSpec {
		cols = append(cols, "thinking_spec_json")
	}
	if opt.thinkingDowngrade {
		cols = append(cols, "thinking_downgrade")
	}
	if opt.contextTrim {
		cols = append(cols, "context_trim_json")
	}
	if opt.contextBudget {
		cols = append(cols, "context_budget_json")
	}
	if opt.sessionCache {
		cols = append(cols, "session_cache_source")
	}
	if opt.protocol {
		cols = append(cols, "protocol")
	}
	if opt.upstreamStatus {
		cols = append(cols, "upstream_status")
	}
	if opt.retryCount {
		cols = append(cols, "retry_count")
	}
	if opt.errorReason {
		cols = append(cols, "error_reason")
	}
	if opt.concurrencyAtStart {
		cols = append(cols, "concurrency_at_start")
	}
	return cols
}

// logRowVals 按 logRowCols 的顺序给出一次请求的全部列值
//
// ql / qlInt 的语义与旧实现一致：可空诊断列缺值写 NULL，
// NOT NULL 的诊断计数列缺值写 0（写 NULL 会让整条 INSERT 失败，
// 曾导致「请求全成功、日志全没有」）。
func logRowVals(p LogParams, reqAt time.Time, ttft int, loc *time.Location,
	clientID, sourceID, sourceKeyID any, keyNote string,
	dbBody, dbErrBody any, payloadPath any, opt logOptCols) []any {
	ql := func(key string) any {
		if p.Quality == nil {
			return nil
		}
		return p.Quality[key]
	}
	qlInt := func(key string) any {
		if p.Quality == nil {
			return 0
		}
		if v, ok := p.Quality[key]; ok && v != nil {
			return v
		}
		return 0
	}
	// upstream_model 是基表既有列：诊断袋有值用诊断袋，否则回退 LogParams.UpstreamModel
	upModel := ql("upstream_model")
	if upModel == nil || upModel == "" {
		if p.UpstreamModel != "" {
			upModel = truncateUTF8(p.UpstreamModel, 100)
		}
	}
	vals := []any{
		clientID, sourceID, sourceKeyID, keyNote,
		truncateUTF8(p.Model, 100),
		BoolInt(p.Stream), BoolInt(p.Success), p.HTTP, p.MS, ttft, p.Chars,
		truncateUTF8(p.Error, 500),
		p.Tokens.Prompt, p.Tokens.Completion, p.Tokens.Cached,
		dbBody, dbErrBody,
		reqAt.In(loc).Format("2006-01-02 15:04:05"),
		p.MessagesCount, p.PromptCharsSent, p.TrimApplied, p.TrimmedMsgCount, p.ToolsCount,
		dbTimeOrNil(p.RecvAt, loc), dbTimeOrNil(p.SentAt, loc), dbTimeOrNil(p.RespAt, loc),
		payloadPath,
		upModel, qlInt("tool_calls_count"), ql("finish_reason"),
		ql("protocol_in"), ql("protocol_out"),
		qlInt("model_identity_changed"), ql("identity_change_reason"), ql("parameter_profile"),
		qlInt("reasoning_content_stripped"), ql("protocol_findings"), ql("response_state"),
		dbErrSource(p.ErrorSource),
		BoolInt(p.IsAdminTest),
		// 空串落库而不是 NULL：让「没记」与「记了是空」在查询时同形态。
		p.IPInfo.Final, p.IPInfo.Direct, p.IPInfo.Forwarded,
		p.SessionFP, p.SessionMsgCount,
	}
	if opt.requestID {
		vals = append(vals, truncateUTF8(p.RequestID, 64))
	}
	if opt.capabilitySnapshot {
		vals = append(vals, p.CapabilitySnapshotID)
	}
	if opt.upstreamVersion {
		vals = append(vals, truncateUTF8(p.UpstreamModelVersion, 64))
	}
	if opt.dispatchDecisionID {
		vals = append(vals, p.DispatchDecisionID)
	}
	if opt.sessionID {
		vals = append(vals, truncateUTF8(p.SessionID, 191))
	}
	if opt.dispatchStrategy {
		vals = append(vals, truncateUTF8(p.DispatchStrategy, 64))
	}
	if opt.estPrompt {
		vals = append(vals, p.EstPromptTokens)
	}
	if opt.estCompletion {
		vals = append(vals, p.EstCompletionTokens)
	}
	if opt.estEstimatorID {
		vals = append(vals, truncateUTF8(p.EstEstimatorID, 64))
	}
	if opt.thinkingSpec {
		vals = append(vals, truncateUTF8(p.ThinkingSpecJSON, 4000))
	}
	if opt.thinkingDowngrade {
		vals = append(vals, truncateUTF8(p.ThinkingDowngrade, 64))
	}
	if opt.contextTrim {
		vals = append(vals, truncateUTF8(p.ContextTrimJSON, 4000))
	}
	if opt.contextBudget {
		vals = append(vals, truncateUTF8(p.ContextBudgetJSON, 4000))
	}
	if opt.sessionCache {
		vals = append(vals, truncateUTF8(p.SessionCacheSource, 32))
	}
	if opt.protocol {
		vals = append(vals, truncateUTF8(p.Protocol, 16))
	}
	if opt.upstreamStatus {
		vals = append(vals, p.UpstreamStatus)
	}
	if opt.retryCount {
		vals = append(vals, p.RetryCount)
	}
	if opt.errorReason {
		vals = append(vals, truncateUTF8(p.ErrorReason, 64))
	}
	if opt.concurrencyAtStart {
		vals = append(vals, p.ConcurrencyAtStart)
	}
	return vals
}
