// 本文件由 logging.go 按职责拆分而来（原文件超 200 行硬上限）。
package app

import (
	"log"
)

// LogRequest 写请求日志并更新各类计数
//
// 返回新插入的 request_logs.id（0 = 写入失败）。
//
// **为什么必须返回 id**（2026-12-05）：cost 列原先没有任何写入点——
// 扣费发生在 LogRequest 之后（需要 request_log_id 关联余额流水），
// 而 BillingCharge 拿到的是调用方传进去的 0，于是 request_logs.cost
// 永远是默认值 0.000000。实测生产库 3541 条日志 SUM(cost)=0，
// 而 balance_logs 有 22442 笔、合计 -327 元，两者完全对不上：
// 钱包「消费去向」按档位拆分、按模型算成本全部归零，
// 定价决策没有任何数据支撑。
//
// 所以由本函数把 id 交回去，BillingCharge 再用它回写 cost。
// 调用方必须在**同一个 goroutine 内**先 LogRequest 再 BillingCharge，
// 否则 UPDATE 会跑在 INSERT 之前（行还不存在，影响 0 行，静默丢失）。
func (a *App) LogRequest(p LogParams) int64 {
	// 载荷落盘/降级决策见 logging_payload.go 的 resolvePayload
	dbBody, dbErrBody, payloadPath, parts := a.resolvePayload(p)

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

	// mydb.Pool.Exec 的返回顺序是 (affected, lastInsertID, err)。
	//
	// **2026-12-06 修**：这里原写作 `insertID, _, err :=`，于是 insertID 拿到的
	// 是「影响行数」——INSERT 恒为 1。后果是连锁的：
	//   request_logs.cost 回写永远 UPDATE id=1（行不存在）→ 全库 cost=0；
	//   balance_logs.request_log_id 全为 1 → 流水与日志彻底对不上。
	// 生产库实测：20513 笔流水 request_log_id 全部 = 1，request_logs 主键已到 90579。
	_, insertID, err := a.DB.Exec(
		`INSERT INTO request_logs
			(client_key_id, source_id, source_key_id, source_key_note, model, stream, status,
			 status_code, response_ms, ttft_ms, prompt_chars, error_message,
			 prompt_tokens, completion_tokens, cached_tokens, request_body, upstream_error, requested_at,
			 messages_count, prompt_chars_sent, trim_applied, trimmed_messages_count, tools_count,
			 recv_at, sent_at, resp_at, payload_path,
			 upstream_model, tool_calls_count, finish_reason, protocol_in, protocol_out,
			 model_identity_changed, identity_change_reason, parameter_profile,
			 reasoning_content_stripped, protocol_findings, response_state, error_source,
			 is_admin_test, client_ip, client_ip_direct, client_ip_forwarded,
			 session_fp, session_msg_count)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,
		         ?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		clientID, sourceID, sourceKeyID, keyNote,
		truncateUTF8(p.Model, 100),
		BoolInt(p.Stream), BoolInt(p.Success), p.HTTP, p.MS, ttft, p.Chars,
		truncateUTF8(p.Error, 500),
		p.Tokens.Prompt, p.Tokens.Completion, p.Tokens.Cached,
		dbBody, dbErrBody,
		reqAt.In(a.locOrUTC()).Format("2006-01-02 15:04:05"),
		p.MessagesCount, p.PromptCharsSent, p.TrimApplied, p.TrimmedMsgCount, p.ToolsCount,
		dbTimeOrNil(p.RecvAt, a.locOrUTC()), dbTimeOrNil(p.SentAt, a.locOrUTC()), dbTimeOrNil(p.RespAt, a.locOrUTC()),
		payloadPath,
		ql("upstream_model"), qlInt("tool_calls_count"), ql("finish_reason"),
		ql("protocol_in"), ql("protocol_out"),
		qlInt("model_identity_changed"), ql("identity_change_reason"), ql("parameter_profile"),
		qlInt("reasoning_content_stripped"), ql("protocol_findings"), ql("response_state"),
		dbErrSource(p.ErrorSource),
		BoolInt(p.IsAdminTest),
		// 请求来源 IP 三列（2026-12-11）：空串落库而不是 NULL，让「没记」
		// 与「记了是空」在查询时同形态；长度已由 IPInfo 生成时截断。
		p.IPInfo.Final, p.IPInfo.Direct, p.IPInfo.Forwarded,
		// 会话溯源两列（2026-12-15）：空串同样表示「未能识别会话」，不写 NULL。
		p.SessionFP, p.SessionMsgCount,
	)
	if err != nil {
		// 日志失败不能影响响应，但绝不能静默：这条曾被吞掉，导致
		// 「请求全成功、日志全没有」，排查时完全看不出原因。
		log.Printf("[log] 请求日志写入失败（不影响本次响应）：%v", err)
		return 0
	}

	// 分段正文（落盘降级且单段超限时）：日志行插入后写，需要 log_id 关联
	if len(parts) > 0 {
		a.PayloadPartsWrite(insertID, parts)
	}

	// 全站累计 token（独立表，BIGINT 无上限）
	if p.Success {
		// 2026-12-11 修正重复计缓存。
		//
		// 旧公式 prompt + completion + cached 把缓存加了两遍：OpenAI/DeepSeek
		// 形状的上游，prompt_tokens **已经包含** cached_tokens。实测全库
		// cached > prompt 的行是 0，说明本站所有源都属于这一形状，
		// 正确总量应为 prompt + completion。
		//
		// 但不能简单写成 prompt + completion：Anthropic 形状的上游把
		// cache_read_input_tokens 单列、input_tokens 不含它（见
		// SplitUsage 的同类说明）。SplitUsage 的三项之和恰好是
		// max(prompt, cached) + completion：两种形状都不重复、也不少计，
		// 且负值钳制与扣费路径共用同一份实现。
		parts := SplitUsage(p.Tokens)
		sum := int(parts.Hit + parts.Miss + parts.Out)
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
	return insertID
}
