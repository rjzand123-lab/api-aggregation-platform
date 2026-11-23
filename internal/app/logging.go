// 请求日志与计费扣款。
//
// 对齐 PHP common/proxy-logger.php（log_request）与 common/billing-core.php（billing_charge）。
// 关键点：
//   - 429 只计请求数、不累加 consecutive_fail（限流是源级状态，不是密钥失效；
//     否则重试几轮后唯一的 Key 会被误降级，表现为「明明只有一个源却提示限流冷却」）
//   - 400/404/413/422 与 2xx 只计失败数、不累加 consecutive_fail（是请求问题不是密钥问题）
//   - 成功时累加 usage_totals（独立表，清空日志不影响累计，BIGINT 无上限）
//   - 扣费后立即失效该密钥的 auth 缓存，否则封顶检查会滞后一个 TTL 被并发打穿
package app

import (
	"log"
	"strings"
	"time"
)

// LogParams 日志参数
type LogParams struct {
	Client    *Client
	Source    map[string]any
	SourceKey map[string]any
	Model     string
	Stream    bool
	Success   bool
	HTTP      int
	MS        int
	TTFTMs    int
	Chars     int
	Error     string
	Tokens    Usage
	Body      []byte
	ErrorBody []byte
	RequestedAt time.Time
	RecvAt      time.Time
	SentAt      time.Time
	RespAt      time.Time

	// 质量诊断字段（与 request_logs 列同名，随同一次 INSERT 写入）
	MessagesCount   int
	PromptCharsSent int
	TrimApplied     int
	TrimmedMsgCount int
	ToolsCount      int

	// Quality 诊断袋快照：protocol_findings / response_state / parameter_profile /
	// upstream_model / finish_reason / tool_calls_count / model_identity_changed 等。
	// 为 nil 时这些列一律写 NULL（开关关闭时的默认路径）。
	Quality map[string]any
}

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
			 reasoning_content_stripped, protocol_findings, response_state)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,
		         ?,?,?,?,?,?,?,?,?,?,?)`,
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

// sourceKeyCount 更新上游密钥计数
func (a *App) sourceKeyCount(keyID int, success bool, http int) {
	switch {
	case success:
		a.DB.Exec(`UPDATE source_keys SET success_count = success_count + 1,
			request_count = request_count + 1, consecutive_fail = 0, last_used = NOW() WHERE id = ?`, keyID)
	case http == 429:
		// 限流：只计请求数，不累计失败/降级
		a.DB.Exec("UPDATE source_keys SET request_count = request_count + 1, last_used = NOW() WHERE id = ?", keyID)
	case http == 400 || http == 404 || http == 413 || http == 422 || (http >= 200 && http < 300):
		// 客户端/内容类错误：只计数不累计连续失败
		a.DB.Exec(`UPDATE source_keys SET fail_count = fail_count + 1,
			request_count = request_count + 1, last_used = NOW() WHERE id = ?`, keyID)
	default:
		a.DB.Exec(`UPDATE source_keys SET fail_count = fail_count + 1,
			request_count = request_count + 1, consecutive_fail = consecutive_fail + 1,
			last_used = NOW() WHERE id = ?`, keyID)
	}
}

// BillingCharge 上游成功后的扣费：算价 → 折扣 → 扣余额 → 累加密钥已用额度 → 回写日志
//
// model 是**源内真实模型名**（模块 F：别名只是对外展示名，计费按真名算，
// 否则「同一个真模型通过不同别名调用」会按两套价格计费，账目对不上）。
// fallbackModel 用于真名没有配费率时回落（通常传对外别名，例如别名
// deepseek-flash 已配全站费率、而新接入的上游真名还没来得及配价）。
//
// 「本次是否用到额外额度」由本函数**自行判定**（依据最终实际使用源的 tier
// 是否超出密钥所有者的等级范围），不由调用方传参：调用链上有主源/备源/
// 换模型重试多条路径，任何一处漏传都会让额度记账与折扣静默失效。
//
// 返回本次消费（元）。
func (a *App) BillingCharge(c *Client, sourceID int, model, fallbackModel string, tokens Usage, requestLogID int64) float64 {
	userID := BillingUserID(c)
	if userID <= 0 {
		return 0
	}
	price := a.BillingPrice(sourceID, model)
	if price == nil && fallbackModel != "" && fallbackModel != model {
		// 真名无规则：回落别名规则（别名往往是用户视角的「同一个模型」，
		// 新建源漏配费率时不至于整单漏计费）
		price = a.BillingPrice(sourceID, fallbackModel)
	}
	cost := BillingCost(price, BillingTokens{
		Prompt: tokens.Prompt, Completion: tokens.Completion, Cached: tokens.Cached,
	})

	// 本次是否用到额外额度（超出原等级档位的调用）
	usedExtra := a.UsedExtraTier(c, sourceID)

	// 价格系数：等级折扣（仅超额调用）+ 额外额度扣费模式，取最低值。
	//
	// 注意这里必须在 cost<=0 的早退**之前**算：即使本次价格算出来是 0
	// （如谷时价配成 0），也仍要记录 token 消耗，否则「免费模型调用」
	// 会绕过额度计量，用户拿额度去刷零价模型等于额度永不消耗。
	factor := a.GrantPriceFactor(c, usedExtra)
	charged := roundTo(cost*factor, 6)

	if cost <= 0 {
		// 价格算出来是 0：不写余额流水（0 元流水会让账目里充满无意义记录），
		// 但仍计 token 用量，保证额度不会被零价模型绕过。
		if usedExtra {
			a.GrantConsume(userID, int64(tokens.Prompt+tokens.Completion+tokens.Cached))
		}
		return 0
	}

	if charged <= 0 {
		// 系数为 0（不扣余额模式）：同上，只计用量不写流水。
		if usedExtra {
			a.GrantConsume(userID, int64(tokens.Prompt+tokens.Completion+tokens.Cached))
		}
		return 0
	}

	a.billingApply(userID, -charged, "consume", "模型 "+model+" 调用消费", "system", billingMeta{
		KeyID:        c.KeyID,
		Model:        model,
		SourceID:     sourceID,
		Tokens:       tokens,
		RequestLogID: requestLogID,
	})

	// 累加密钥已用额度（按实收金额，不是原价：否则「半价」在封顶校验里
	// 仍按全价累计，用户会提前撞到 quota_limit）
	if c.KeyID > 0 {
		a.DB.Exec("UPDATE client_keys SET quota_used = quota_used + ? WHERE id = ?", charged, c.KeyID)
		// 立即失效该密钥的 auth 缓存：封顶检查读的是缓存里的 quota_used，
		// 不失效的话最多滞后一个 TTL（15s），会被并发请求打穿
		if kv := strOf(c.Key, "key_value"); kv != "" {
			a.l1.del("auth:" + kv)
			a.Redis.Del("auth:" + kv)
		}
	}

	// 额度消耗记账：按 token 总量（输入+输出+缓存命中）累加。
	//
	// 为什么用总量而不是「输入+输出」：缓存命中的 token 同样是上游实际
	// 处理的量，且本项目 usage_totals 的全站口径也是三者之和，保持一处口径
	// 才不会出现「用户看剩余额度还剩很多，后台按另一口径算已用尽」。
	if usedExtra {
		a.GrantConsume(userID, int64(tokens.Prompt+tokens.Completion+tokens.Cached))
	}
	return charged
}

// billingMeta 计费元信息
type billingMeta struct {
	KeyID        int
	Model        string
	SourceID     int
	Tokens       Usage
	RequestLogID int64
	GrantPart    float64
	ExpireDays   int
}

// billingApply 余额变动核心（入账与扣减同一入口）
//
// delta 正=入账、负=扣减；扣减按「先扣赠送、不足再扣充值」自动拆分。
// 余额/赠送均 clamp ≥0：防止「充值少量后发起超大请求」把余额扣成负数（透支白嫖）。
func (a *App) billingApply(userID int, delta float64, typ, remark, operator string, meta billingMeta) {
	row, err := a.DB.QueryRow(
		"SELECT balance, granted_balance, granted_expire_at FROM users WHERE id = ?", userID)
	if err != nil || row == nil {
		return
	}
	delta = roundTo(delta, 6)

	// 赠送额度按批次结算过期（2026-11-23）：
	// 先让已到期批次清零，再读 granted_balance —— 否则「已过期但未结算」的
	// 金额会被当成可用赠送参与扣费拆分，用户就白用了本该失效的额度。
	// 结算差额的最后一步（granted_balance 减到未过期之和）在下面统一做。
	a.expireGrantBatchesInto(userID)

	granted := floatOf(row, "granted_balance")

	var grantDelta float64
	if delta < 0 {
		// 扣减：先扣赠送，扣的必须是**未过期**批次（FIFO：先到期的先扣）。
		//
		// 批次剩余之和可能小于 granted_balance（历史无批次入账的赠送），
		// 那部分无法定位到批次，只能按「无批次赠送」随总额一起扣掉——
		// 因此这里不比对 fromBatch 与 want 的差额，GrantBatchesConsume
		// 能扣多少扣多少，剩下的由下面统一的 UPDATE 从总额里扣。
		want := minFloat(granted, -delta)
		a.GrantBatchesConsume(userID, want)
		grantDelta = -want
	} else {
		grantDelta = roundTo(minFloat(maxFloat(meta.GrantPart, 0), delta), 6)
		if grantDelta > 0 {
			// 每笔赠送入账都单独成批：这样不同有效期的赠送互不影响。
			// ExpireDays <= 0 表示永不过期（写成 NULL 的批次）。
			a.GrantBatchAdd(userID, grantDelta, grantBatchSourceOf(typ), remark, meta.ExpireDays)
		}
	}

	// 余额与赠送均 clamp ≥0
	a.DB.Exec("UPDATE users SET granted_balance = GREATEST(0, granted_balance + ?), balance = GREATEST(0, balance + ?) WHERE id = ?",
		grantDelta, delta, userID)

	// 流水：balance_after 与 UPDATE 的 clamp 保持一致
	balanceAfter := roundTo(maxFloat(0, floatOf(row, "balance")+delta), 6)

	var clientKeyID any
	if meta.KeyID > 0 {
		clientKeyID = meta.KeyID
	}
	var sourceID any
	if meta.SourceID > 0 {
		sourceID = meta.SourceID
	}
	var logID any
	if meta.RequestLogID > 0 {
		logID = meta.RequestLogID
	}
	a.DB.Exec(
		`INSERT INTO balance_logs
			(user_id, client_key_id, type, amount, balance_after, grant_part, model, source_id,
			 prompt_tokens, completion_tokens, cached_tokens, request_log_id, remark, operator)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		userID, clientKeyID, typ, delta, balanceAfter, absFloat(grantDelta),
		truncateUTF8(meta.Model, 100), sourceID,
		maxInt(0, meta.Tokens.Prompt), maxInt(0, meta.Tokens.Completion), maxInt(0, meta.Tokens.Cached),
		logID, truncateUTF8(remark, 200), truncateUTF8(operator, 50))
}

// ---------------------------------------------------------------- 工具

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// truncateUTF8 按 UTF-8 边界截断（对应 PHP 的 mb_strcut）
func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut-- // 退到多字节字符起点
	}
	return s[:cut]
}

var _ = strings.TrimSpace

// dbTimeOrNil 时间转 DB 值（零值写 NULL，避免 0000-00-00）
//
// recv_at / sent_at / resp_at 是毫秒级时间列，用于诊断「请求在哪一段耗时」。
// 早期这三个字段只在结构体里定义、从未写入，导致日志里全是 NULL，
// 出问题时无法区分是网络慢、上游慢还是我们自己处理慢。
func dbTimeOrNil(t time.Time, loc *time.Location) any {
	if t.IsZero() {
		return nil
	}
	return t.In(loc).Format("2006-01-02 15:04:05.000")
}
