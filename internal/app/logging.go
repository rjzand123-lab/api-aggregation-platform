// 请求日志与计费扣款。
// 详细决策记录已移入知识库与提交说明。
package app

import (
	"errors"
	"log"
	"time"
)

// LogParams 日志参数
type LogParams struct {
	Client      *Client
	Source      map[string]any
	SourceKey   map[string]any
	Model       string
	Stream      bool
	Success     bool
	HTTP        int
	MS          int
	TTFTMs      int
	Chars       int
	Error       string
	Tokens      Usage
	Body        []byte
	ErrorBody   []byte
	RequestedAt time.Time
	RecvAt      time.Time
	SentAt      time.Time
	RespAt      time.Time

	// PendingID 入口占位行的 request_logs.id（0 = 没有占位行，结束时就新插一行）
	//
	// 见 logging_pending.go：请求一进来先写 status=2 的占位行，结束时用这个 id
	// 回填整行并改成 0/1。为 0 时（后台测试、老调用点）走原来的 INSERT。
	PendingID int64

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

	// ErrorSource 错误来源（upstream / platform / network，空 = 未判定）
	// 详细决策记录已移入知识库与提交说明。
	ErrorSource string

	// IsAdminTest 本次是否为管理端「单行可用性测试」触发的请求
	// 详细决策记录已移入知识库与提交说明。
	IsAdminTest bool

	// IP 请求来源三值快照（2026-12-11，见 clientip_info.go 的文件头）
	// 详细决策记录已移入知识库与提交说明。
	IPInfo IPInfo

	// SessionFP 会话指纹（2026-12-15）：转发层做会话粘性用的那个值，原样落库。
	//
	// 为什么落的必须是它、不能另算一遍：日志要与绑定键对得上，
	// 两套哈希会让「日志显示同一对话」与「实际换了账号」互相矛盾。
	SessionFP       string
	SessionMsgCount int

	// RequestID 本次请求的统一 Request ID（observability 中间件生成，落 request_logs.request_id）
	RequestID string

	// CapabilitySnapshotID 本次请求引用的能力快照 id（0=未写/未命中）
	CapabilitySnapshotID int64
	// UpstreamModelVersion 本次实际使用的上游模型版本（可空）
	UpstreamModelVersion string
	// SessionID 归一化会话 ID（阶段 4；空串不写该列）
	SessionID string
	// DispatchDecisionID 本次请求关联的调度决策 id（0=无/未采样）
	DispatchDecisionID int64
	// DispatchStrategy 最终生效调度策略链（逗号分隔）
	DispatchStrategy string

	// ---- 阶段 5 上下文与思考诊断（全部可选，空值写 NULL，缺列自动省略）----
	// EstPromptTokens 估算的 prompt token（与真实 Prompt 严格分开，不写 prompt_tokens）
	EstPromptTokens int
	// EstCompletionTokens 估算的 completion token
	EstCompletionTokens int
	// EstEstimatorID 估算器标识与版本，如 text/1.0+mm/1.0
	EstEstimatorID string
	// ThinkingSpecJSON 思考参数解析与最终下发摘要（脱敏，不含思考正文）
	ThinkingSpecJSON string
	// ThinkingDowngrade 思考降级码（effort_clamped/thinking_unsupported/budget_clamped/...）
	ThinkingDowngrade string
	// ContextTrimJSON TrimInfo 摘要（仅发生裁剪时写）
	ContextTrimJSON string
	// ContextBudgetJSON 上下文预算分解摘要
	ContextBudgetJSON string
	// SessionCacheSource 本地缓存命中估算来源（空=上游原始，gateway_estimate=网关估算）
	SessionCacheSource string

	// ---- 阶段 8 可观测性指标列（迁移新增，缺列时自动省略）----
	// Protocol 入站协议名（openai / anthropic / responses）
	Protocol string
	// UpstreamModel 实际上游模型名（复用已有 upstream_model 列，诊断袋无值时兜底）
	UpstreamModel string
	// UpstreamStatus 上游真实 HTTP 状态（无响应记 0）
	UpstreamStatus int
	// RetryCount 上游重试次数（尝试数 - 1）
	RetryCount int
	// ErrorReason 归一化错误原因（空值时由 LogRequest 按 NormalizeErrorReason 自动补齐）
	ErrorReason string
	// ConcurrencyAtStart 请求开始时的并发数
	ConcurrencyAtStart int
}

// 错误来源常量（写入 request_logs.error_source）
const (
	// ErrSourceUpstream 上游返回了 HTTP 错误，我们把它的状态码透传给客户端
	ErrSourceUpstream = "upstream"
	// ErrSourcePlatform 本站自己拒绝（冷却/无源/参数校验/密钥无效）
	ErrSourcePlatform = "platform"
	// ErrSourceNetwork 没拿到上游 HTTP 响应（连接失败/超时/客户端断开）
	ErrSourceNetwork = "network"
)

// dbErrSource 错误来源入库值：空串写 NULL（无错误或未判定）
func dbErrSource(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ---- 合并自 logging_part2.go ----

// 本文件由 logging.go 按职责拆分而来（原文件超 200 行硬上限）。

// LogRequest 写请求日志并更新各类计数
// 详细决策记录已移入知识库与提交说明。
func (a *App) LogRequest(p LogParams) int64 {
	// 阶段 8 T8.9：错误原因为空时按原始文案/状态/来源自动归一化（成功后返回空串）
	if p.ErrorReason == "" {
		p.ErrorReason = NormalizeErrorReason(p.Error, p.HTTP, p.ErrorSource)
	}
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

	// 诊断列取值（ql / qlInt）与列顺序统一在 logging_rowvals.go：
	// 那里按 NOT NULL 与否分开取，缺值的诊断计数写 0 而不是 NULL——
	// 早期写 NULL 会让整条 INSERT 报 1048 并被静默吞掉，
	// 表现为「请求全成功、日志全没有」。

	// 写库：有占位行就 UPDATE 补齐，没有则照旧 INSERT（见 logging_pending.go）。
	// 详细决策记录已移入知识库与提交说明。
	// 迁移新增列可能尚未建立（发版窗口）：有值且列存在才带该列，缺列不报错。
	opt := logOptCols{
		requestID:          p.RequestID != "" && a.requestIDColumnReady(),
		capabilitySnapshot: p.CapabilitySnapshotID > 0 && a.requestLogColumnReady("capability_snapshot_id"),
		upstreamVersion:    p.UpstreamModelVersion != "" && a.requestLogColumnReady("upstream_model_version"),
		dispatchDecisionID: p.DispatchDecisionID > 0 && a.requestLogDispatchColumnReady("dispatch_decision_id"),
		sessionID:          p.SessionID != "" && a.requestLogDispatchColumnReady("session_id"),
		dispatchStrategy:   p.DispatchStrategy != "" && a.requestLogDispatchColumnReady("dispatch_strategy"),
		estPrompt:          p.EstPromptTokens > 0 && a.requestLogContextColumnReady("est_prompt_tokens"),
		estCompletion:      p.EstCompletionTokens > 0 && a.requestLogContextColumnReady("est_completion_tokens"),
		estEstimatorID:     p.EstEstimatorID != "" && a.requestLogContextColumnReady("est_estimator_id"),
		thinkingSpec:       p.ThinkingSpecJSON != "" && a.requestLogContextColumnReady("thinking_spec_json"),
		thinkingDowngrade:  p.ThinkingDowngrade != "" && a.requestLogContextColumnReady("thinking_downgrade"),
		contextTrim:        p.ContextTrimJSON != "" && a.requestLogContextColumnReady("context_trim_json"),
		contextBudget:      p.ContextBudgetJSON != "" && a.requestLogContextColumnReady("context_budget_json"),
		sessionCache:       p.SessionCacheSource != "" && a.requestLogSessionCacheColumnReady(),
		protocol:           p.Protocol != "" && a.requestLogColumnReady("protocol"),
		upstreamStatus:     p.UpstreamStatus > 0 && a.requestLogColumnReady("upstream_status"),
		retryCount:         p.RetryCount > 0 && a.requestLogColumnReady("retry_count"),
		errorReason:        p.ErrorReason != "" && a.requestLogColumnReady("error_reason"),
		concurrencyAtStart: p.ConcurrencyAtStart > 0 && a.requestLogColumnReady("concurrency_at_start"),
	}
	vals := logRowVals(p, reqAt, ttft, a.locOrUTC(), clientID, sourceID, sourceKeyID, keyNote,
		dbBody, dbErrBody, payloadPath, opt)
	insertID := p.PendingID
	var err error
	if insertID > 0 {
		insertID, err = a.updateLogRow(insertID, vals, opt)
	} else {
		insertID, err = a.insertLogRow(vals, opt)
	}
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
		// 详细决策记录已移入知识库与提交说明。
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

	// 阶段 7 T7.8：TPM 分钟桶累加（tpm:key:<id>:<minute>），在日志落库后同源计入。
	// 只计成功请求的 token，归属分钟取请求开始时刻（见 tpm.go 的 TPMAdd）。
	if p.Success && p.Client != nil && p.Tokens.Prompt+p.Tokens.Completion > 0 {
		a.TPMAdd(p.Client.KeyID, p.RequestedAt, p.Tokens.Prompt+p.Tokens.Completion)
	}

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
	// 阶段 8 T8.3：结构化日志（一行 JSON、按天轮转、脱敏；失败静默）
	a.logRequestStructured(p, insertID)
	return insertID
}

// ---- 合并自 logging_part3.go ----

// 本文件由 logging.go 按职责拆分而来（原文件超 200 行硬上限）。
// 豁免：205 行（200 目标线之上，240 死线之下）。原因：本文件只有 BillingCharge 一个 183 行函数，内部依次是算价→折扣→扣余额→累加密钥已用额度→回写日志；它是计费唯一入口，按步骤拆出去会让「扣费只此一处」这条约束失效。
// 已确认：无重复代码（check-duplicates.sh 已跑，本文件无真重复函数）、职责单一、无法按子流程继续拆。

// BillingCharge 上游成功后的扣费：算价 → 折扣 → 扣余额 → 累加密钥已用额度 → 回写日志
// 详细决策记录已移入知识库与提交说明。
func (a *App) BillingCharge(c *Client, sourceID, sourceKeyID int, model, fallbackModel string, tokens Usage, requestLogID int64, stream bool) float64 {
	userID := BillingUserID(c)
	if userID <= 0 {
		return 0
	}
	// 阶段 6：新账本路径（预扣 → 结算/释放）。billing_v2=0 时走旧实现（回滚）。
	if a.BillingV2Enabled() {
		return a.billingChargeV2(c, userID, sourceID, sourceKeyID, model, fallbackModel, tokens, requestLogID, stream)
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

	// 免费模型（2026-12-02）：目录里标了 is_free 的模型既不扣钱、
	// 详细决策记录已移入知识库与提交说明。
	freeModel := a.IsFreeModelAny(model, fallbackModel)

	// 价格系数：等级折扣（仅超额调用）+ 额外额度扣费模式，取最低值。
	//
	// 注意这里必须在 cost<=0 的早退**之前**算：即使本次价格算出来是 0
	// （如谷时价配成 0），也仍要记录 token 消耗，否则「免费模型调用」
	// 会绕过额度计量，用户拿额度去刷零价模型等于额度永不消耗。
	factor := a.GrantPriceFactor(c, usedExtra)

	// 跨档倍率（2026-11-27 新增）：用户调用高于自己等级的档位时加价。
	// 详细决策记录已移入知识库与提交说明。
	factor *= a.paygTierFactorFor(sourceID)

	// 用户使用自己的账号（贡献密钥 / 自建渠道）：只收平台服务费（模型原价 × 1%），
	// 固定从余额扣，不消耗额度包。
	ownKey := a.IsOwnContributedKey(userID, sourceKeyID)
	ownerID := 0
	if src := a.SourceByID(sourceID); src != nil {
		ownerID = SourceOwnerID(src)
	}
	ownSource := ownerID > 0 && ownerID == userID
	ownAccount := ownKey || ownSource
	if ownAccount {
		factor = PlatformFeeFactor
	}
	charged := roundTo(cost*factor, 6)

	// 免费模型：价格系数直接归零，且不消耗额度包。
	// 放在 factor 计算之后、charged 之前，是为了让上面的折扣/跨档倍率
	// 逻辑保持原样（免费模型不参与任何加价/打折的计算路径）。
	if freeModel {
		factor = 0
		charged = 0
		usedExtra = false
	}

	// 先把「这次按原价值多少钱」写进 request_logs。
	// 详细决策记录已移入知识库与提交说明。
	a.writeRequestLogCost(requestLogID, cost)

	// 零价/零系数早退：仍然要计额度用量。
	// 详细决策记录已移入知识库与提交说明。
	if cost <= 0 || charged <= 0 {
		if !freeModel {
			a.consumeTokenPlan(c, userID, tokens, sourceID, 0, model, 0, stream)
		}
		return 0
	}

	// 自有账号：只收平台服务费，固定从余额扣（不走额度包通道）
	if ownAccount {
		a.billingApply(userID, -charged, "consume", "模型 "+model+" 平台服务费", "system", billingMeta{
			KeyID:        c.KeyID,
			Model:        model,
			SourceID:     sourceID,
			Tokens:       tokens,
			RequestLogID: requestLogID,
		}, stream)
		if c.KeyID > 0 {
			a.DB.Exec("UPDATE client_keys SET quota_used = quota_used + ? WHERE id = ?", charged, c.KeyID)
			if kv := strOf(c.Key, "key_value"); kv != "" {
				a.l1.del("auth:" + kv)
				a.Redis.Del("auth:" + kv)
			}
		}
		a.payoutUserSourceOwner(ownerID, userID, sourceID, model, cost, requestLogID)
		return charged
	}

	// ===== 2026-12-04 双通道分流 =====
	// 详细决策记录已移入知识库与提交说明。
	// 用最终实际源的档位选择口袋：与 gate 的密钥档位口径一致，源查不到或
	// 档位非法时才回落到密钥自身档位。
	tier := keyTierOf(c)
	if src := a.SourceByID(sourceID); src != nil {
		if t := TierEffective(intOf(src, "tier")); t >= 0 && t <= TierMax {
			tier = t
		}
	}
	channel := a.pickBillingChannelForTier(c, tier)
	if channel == ChannelTokenPlan {
		// Token Plan 通道：不动余额，只消耗包内 token。
		// 详细决策记录已移入知识库与提交说明。
		a.consumeTokenPlan(c, userID, tokens, sourceID, charged, model, requestLogID, stream)
		// 密钥封顶仍要累计：封顶是「这把密钥一共花了多少钱」的闸门，
		// 与从哪个口袋出无关（否则用户可以靠买包绕开封顶）。
		if c.KeyID > 0 {
			a.DB.Exec("UPDATE client_keys SET quota_used = quota_used + ? WHERE id = ?", charged, c.KeyID)
			if kv := strOf(c.Key, "key_value"); kv != "" {
				a.l1.del("auth:" + kv)
				a.Redis.Del("auth:" + kv)
			}
		}
		a.payoutUserSourceOwner(ownerID, userID, sourceID, model, cost, requestLogID)
		return charged
	}

	// allowNegative 只在流式路径放行：非流式请求没有「已发出但还没计费的内容」，
	// 扣成负数没有任何正当理由（见 billingApply 的函数注释）。
	a.billingApply(userID, -charged, "consume", "模型 "+model+" 调用消费", "system", billingMeta{
		KeyID:        c.KeyID,
		Model:        model,
		SourceID:     sourceID,
		Tokens:       tokens,
		RequestLogID: requestLogID,
	}, stream)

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
	a.payoutUserSourceOwner(ownerID, userID, sourceID, model, cost, requestLogID)

	// **2026-12-04 移除**：这里原有一段「usedExtra 时 GrantConsume」。
	// 详细决策记录已移入知识库与提交说明。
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

// ---- 合并自 logging_part4.go ----

// 本文件由 logging.go 按职责拆分而来（原文件超 200 行硬上限）。
// 详细决策记录已移入知识库与提交说明。

// errUserNotFound 余额内核找不到用户（入账失败的一种，需调用方感知）
var errUserNotFound = errors.New("用户不存在")

// billingApply 余额变动核心（入账与扣减同一入口）
//
// 阶段 6（billing_v2=1）：走新账本 ledgerApplyV2（adjust 分录 + 双写流水 +
// 镜像 users.balance）；旧实现仅留作 billing_v2=0 旧路径（回滚用）。
func (a *App) billingApply(userID int, delta float64, typ, remark, operator string, meta billingMeta, allowNegative bool) error {
	if userID <= 0 || a.DB == nil {
		return errUserNotFound
	}
	if a.BillingV2Enabled() {
		return a.ledgerApplyV2(userID, delta, typ, remark, operator, meta, allowNegative)
	}
	row, err := a.DB.QueryRow(
		"SELECT balance, granted_balance, granted_expire_at FROM users WHERE id = ?", userID)
	if err != nil || row == nil {
		if err == nil {
			err = errUserNotFound
		}
		log.Printf("billing: 读用户余额失败 user_id=%d: %v", userID, err)
		return err
	}
	delta = roundTo(delta, 6)

	// 赠送额度按批次结算过期（2026-11-23 / 2026-12-07）：
	// 详细决策记录已移入知识库与提交说明。
	if exp := a.expireGrantBatchesInto(userID); exp > 0 {
		if row2, err2 := a.DB.QueryRow(
			"SELECT balance, granted_balance, granted_expire_at FROM users WHERE id = ?", userID); err2 == nil && row2 != nil {
			row = row2
		}
	}

	granted := floatOf(row, "granted_balance")
	if granted < 0 {
		// 脏数据钳 0：负数会让下面的 want 变成负值，进而把「扣赠送」翻成「加赠送」
		granted = 0
	}

	var grantDelta float64
	if delta < 0 {
		// 扣减：先扣赠送，扣的必须是**未过期**批次（FIFO：先到期的先扣）。
		// 详细决策记录已移入知识库与提交说明。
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

	// 余额下限：默认 0，流式透支路径 -MaxNegativeBalanceYuan（见函数注释）
	balanceFloor := balanceFloorFor(allowNegative)
	// 流水金额默认等于请求额；扣不足时改成实扣（见下面的 short 分支）
	amount := delta
	balanceAfter := roundTo(floatOf(row, "balance")+delta, 6)
	short := false
	switch {
	case delta < 0:
		res, derr := a.debitBalance(userID, -delta, balanceFloor, -grantDelta)
		if derr != nil {
			// 余额没写进去就必须让调用方知道：支付入账若在这里静默失败，
			// 订单会继续被标成「已发货」，而用户余额一分没加。
			log.Printf("billing: 扣减余额失败 user_id=%d delta=%v type=%s: %v", userID, delta, typ, derr)
			return derr
		}
		if !res.Full {
			short = true
			amount = -res.Taken
			balanceAfter = res.After
			// 赠送部分按实扣收敛，否则流水里的 grant_part 会大于实际扣掉的赠送
			grantDelta = -minFloat(-grantDelta, res.Taken)
		}
	case delta > 0:
		if cerr := a.creditBalance(userID, delta, grantDelta); cerr != nil {
			log.Printf("billing: 入账失败 user_id=%d delta=%v type=%s: %v", userID, delta, typ, cerr)
			return cerr
		}
	default:
		// delta == 0：管理员把余额改成了原值。不动库，但仍留一条流水
		// （与改造前一致：前端会看到「调整 0 元」这条记录）。
	}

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
	note := remark
	if short {
		note = remark + "（余额不足：应收 " + FmtMoney(-delta, 6) + " 元，实扣 " +
			FmtMoney(absFloat(amount), 6) + " 元）"
	}
	if _, _, err := a.DB.Exec(
		"INSERT INTO balance_logs "+
			"(user_id, client_key_id, type, amount, balance_after, grant_part, model, source_id, "+
			" prompt_tokens, completion_tokens, cached_tokens, request_log_id, remark, operator) "+
			"VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		userID, clientKeyID, typ, amount, balanceAfter, absFloat(grantDelta),
		truncateUTF8(meta.Model, 100), sourceID,
		maxInt(0, meta.Tokens.Prompt), maxInt(0, meta.Tokens.Completion), maxInt(0, meta.Tokens.Cached),
		logID, truncateUTF8(note, 200), truncateUTF8(operator, 50)); err != nil {
		// 余额已改而流水没写：账实不符，必须报错让调用方（资金入账）能
		// 感知到并留下痕迹。扣费路径忽略该错误不影响响应正确性。
		log.Printf("billing: 写余额流水失败 user_id=%d type=%s amount=%v: %v",
			userID, typ, amount, err)
		return err
	}
	if short {
		return &insufficientBalanceError{Want: -delta, Got: absFloat(amount), Floor: balanceFloor}
	}
	return nil
}

// balanceFloorFor 余额钳位下限：普通扣费钳 0，流式透支钳 -MaxNegativeBalanceYuan
//
// 单独提成函数是为了能被单测钉住：这条 SQL 的 clamp 一旦写错（比如把
// allowNegative 的反向传进 GREATEST），只会表现为「偶尔透支一点点」或
// 「用户余额变成负数但没人发现」，编译期与常规回归都看不出来。
func balanceFloorFor(allowNegative bool) float64 {
	if allowNegative {
		return -MaxNegativeBalanceYuan
	}
	return 0
}
