// 本文件由 logging.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"log"
)

// LogRequest 写请求日志并更新各类计数
func (a *App) LogRequest(p LogParams) {
	// 载荷记录：开关打开时正文压缩落盘（不截断），库里只留相对路径；
	// 落盘失败自动降级写库（超 2MB 分段），全链路绝不截断。
	// 开关关闭时只保留一小段上游错误供 429/400 排查。
	var dbBody, dbErrBody any
	var payloadPath any
	var parts []PayloadPart

	if a.PayloadLogEnabled() {
		var bodyPtr, errPtr *string
		if len(p.Body) > 0 {
			s := string(p.Body)
			bodyPtr = &s
		}
		if len(p.ErrorBody) > 0 {
			s := string(p.ErrorBody)
			errPtr = &s
		}
		relPath, inlineBody, inlineErr, seg := a.PayloadStore(bodyPtr, errPtr)
		if relPath != "" {
			payloadPath = relPath
		}
		if inlineBody != nil {
			dbBody = *inlineBody
		}
		if inlineErr != nil {
			dbErrBody = *inlineErr
		}
		parts = seg
	} else {
		if len(p.ErrorBody) > 0 {
			dbErrBody = truncateUTF8(string(p.ErrorBody), 1000)
		}
		if len(p.Body) > 0 && p.HTTP >= 400 && p.HTTP < 500 {
			dbBody = truncateUTF8(string(p.Body), 65536)
		}
	}

	var clientID, sourceID, sourceKeyID any
	var keyNote string
	if p.Client != nil {
		clientID = p.Client.KeyID
	}
	if p.Source != nil {
		sourceID = intOf(p.Source, "id")
	}
	if p.SourceKey != nil {
		sourceKeyID = intOf(p.SourceKey, "id")
		keyNote = truncateUTF8(strOf(p.SourceKey, "note"), 100)
	}

	ttft := p.TTFTMs
	if !p.Stream {
		ttft = -1
	}

	reqAt := p.RequestedAt
	if reqAt.IsZero() {
		reqAt = a.Now()
	}

	// 质量诊断列：从诊断袋取。
	//
	// 关键缺陷（2026-11-22 修复）：这些列里有 3 个在库里是 NOT NULL
	// （tool_calls_count / model_identity_changed / reasoning_content_stripped），
	// 而早期实现对「诊断袋为空」一律写 NULL —— 只要相关质量开关没开
	// （默认就是关的），整条 INSERT 就会报
	//   1048 Column 'tool_calls_count' cannot be null
	// 然后被下面的 `if err != nil { return }` 静默吞掉：
	// 请求本身成功，但 request_logs 里**一条日志都没有**，
	// 后台看日志像「没有请求」，实际是每次都被数据库拒了。
	// 这里按列的可空性分开取值：NOT NULL 列缺值写 0，可空列仍写 NULL。
	ql := func(key string) any {
		if p.Quality == nil {
			return nil
		}
		return p.Quality[key]
	}
	// qlInt 用于 NOT NULL 的诊断计数列：没有值时必须写 0（写 NULL 会整条失败）
	qlInt := func(key string) any {
		if p.Quality == nil {
			return 0
		}
		if v, ok := p.Quality[key]; ok && v != nil {
			return v
		}
		return 0
	}

	insertID, _, err := a.DB.Exec(
		`INSERT INTO request_logs
			(client_key_id, source_id, source_key_id, source_key_note, model, stream, status,
			 status_code, response_ms, ttft_ms, prompt_chars, error_message,
			 prompt_tokens, completion_tokens, cached_tokens, request_body, upstream_error, requested_at,
			 messages_count, prompt_chars_sent, trim_applied, trimmed_messages_count, tools_count,
			 recv_at, sent_at, resp_at, payload_path,
			 upstream_model, tool_calls_count, finish_reason, protocol_in, protocol_out,
			 model_identity_changed, identity_change_reason, parameter_profile,
			 reasoning_content_stripped, protocol_findings, response_state, error_source,
			 is_admin_test)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,
		         ?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		clientID, sourceID, sourceKeyID, keyNote,
		truncateUTF8(p.Model, 100),
		boolInt(p.Stream), boolInt(p.Success), p.HTTP, p.MS, ttft, p.Chars,
		truncateUTF8(p.Error, 500),
		p.Tokens.Prompt, p.Tokens.Completion, p.Tokens.Cached,
		dbBody, dbErrBody,
		reqAt.In(a.loc).Format("2006-01-02 15:04:05"),
		p.MessagesCount, p.PromptCharsSent, p.TrimApplied, p.TrimmedMsgCount, p.ToolsCount,
		dbTimeOrNil(p.RecvAt, a.loc), dbTimeOrNil(p.SentAt, a.loc), dbTimeOrNil(p.RespAt, a.loc),
		payloadPath,
		ql("upstream_model"), qlInt("tool_calls_count"), ql("finish_reason"),
		ql("protocol_in"), ql("protocol_out"),
		qlInt("model_identity_changed"), ql("identity_change_reason"), ql("parameter_profile"),
		qlInt("reasoning_content_stripped"), ql("protocol_findings"), ql("response_state"),
		dbErrSource(p.ErrorSource),
		boolInt(p.IsAdminTest),
	)
	if err != nil {
		// 日志失败不能影响响应，但绝不能静默：这条曾被吞掉，导致
		// 「请求全成功、日志全没有」，排查时完全看不出原因。
		log.Printf("[log] 请求日志写入失败（不影响本次响应）：%v", err)
		return
	}

	// 分段正文（落盘降级且单段超限时）：日志行插入后写，需要 log_id 关联
	if len(parts) > 0 {
		a.PayloadPartsWrite(insertID, parts)
	}

	// 全站累计 token（独立表，BIGINT 无上限）
	if p.Success {
		sum := p.Tokens.Prompt + p.Tokens.Completion + p.Tokens.Cached
		if sum > 0 {
			a.DB.Exec(
				`INSERT INTO usage_totals (id, total_tokens) VALUES (1, ?)
				 ON DUPLICATE KEY UPDATE total_tokens = total_tokens + ?`, sum, sum)
		}
	}

	// 日用量汇总（见 usagedaily.go）：只写 Redis 分钟桶，不直接写库。
	//
	// 必须放在「日志已成功写库」之后：统计与明细同源，日志没落库就不该计入，
	// 否则会出现「图表有数、日志查不到」的对不上账。
	a.UsageDailyAdd(p)

	// 客户端密钥请求数
	if p.Client != nil {
		a.DB.Exec("UPDATE client_keys SET request_count = request_count + 1 WHERE id = ?", p.Client.KeyID)
	}

	// 源累计
	if p.Source != nil {
		col := "fail_count"
		if p.Success {
			col = "success_count"
		}
		a.DB.Exec("UPDATE api_sources SET request_count = request_count + 1, "+col+" = "+col+" + 1 WHERE id = ?",
			intOf(p.Source, "id"))
	}

	// 上游密钥计数
	if p.SourceKey != nil {
		a.sourceKeyCount(intOf(p.SourceKey, "id"), p.Success, p.HTTP)
	}
}
