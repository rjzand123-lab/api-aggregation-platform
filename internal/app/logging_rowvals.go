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

// logRowColsFor 带可选列的列清单：request_id 由迁移新增，缺列时退回 logRowCols。
func logRowColsFor(withRequestID bool) []string {
	if withRequestID {
		return append(append([]string{}, logRowCols...), "request_id")
	}
	return logRowCols
}

// logRowVals 按 logRowCols 的顺序给出一次请求的全部列值
//
// ql / qlInt 的语义与旧实现一致：可空诊断列缺值写 NULL，
// NOT NULL 的诊断计数列缺值写 0（写 NULL 会让整条 INSERT 失败，
// 曾导致「请求全成功、日志全没有」）。
func logRowVals(p LogParams, reqAt time.Time, ttft int, loc *time.Location,
	clientID, sourceID, sourceKeyID any, keyNote string,
	dbBody, dbErrBody any, payloadPath any, withRequestID bool) []any {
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
		ql("upstream_model"), qlInt("tool_calls_count"), ql("finish_reason"),
		ql("protocol_in"), ql("protocol_out"),
		qlInt("model_identity_changed"), ql("identity_change_reason"), ql("parameter_profile"),
		qlInt("reasoning_content_stripped"), ql("protocol_findings"), ql("response_state"),
		dbErrSource(p.ErrorSource),
		BoolInt(p.IsAdminTest),
		// 空串落库而不是 NULL：让「没记」与「记了是空」在查询时同形态。
		p.IPInfo.Final, p.IPInfo.Direct, p.IPInfo.Forwarded,
		p.SessionFP, p.SessionMsgCount,
	}
	if withRequestID {
		vals = append(vals, truncateUTF8(p.RequestID, 64))
	}
	return vals
}
