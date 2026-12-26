// 故障切换与重试：重试常量、bindCtx 与 RateLimitCodes 判定（行为实现见 failover_part2~5）。
// 策略：密钥随机起始防限流；有备源可切时不等待；429 上限 55s 让客户端退避。
package app

import (
	"aiapigo/internal/observability"
	"aiapigo/internal/risk"
	"context"
	"io"
	"log"
	"strings"
	"time"
)

// 重试常量（与 PHP 完全一致）
const (
	// 单 Key 连续失败上限：超过自动跳过
	SourceKeyMaxFail = 3

	// 429 首轮快速重试间隔（秒）
	SourceKeyRetryFirstWait = 2
	// 429 持续时的探测间隔（秒）
	SourceKeyRetryProbeWait = 4
	// 429 挂起总预算（秒），必须小于外层 V1WaitMaxTotal
	SourceKeyRetryMax = 55

	// 多备源遍历上限默认值（settings.failover_max_sources 可覆盖）
	defaultFailoverMaxSources = 3
)

// bindCtx 会话绑定与密钥独占的上下文（零值 = 两个功能都关闭，旧调用方无需感知）。
type bindCtx struct {
	// ClientKeyID 客户端密钥 id（会话绑定的隔离维度）
	ClientKeyID int
	// SourceID 当前源 id（会话绑定的隔离维度）
	//
	// 必须按源隔离：密钥 id 是 source_keys 的全局主键，不同源不通用。
	// 不含源 id 时，failover 切到备源成功后会把绑定写成备源的密钥 id，
	// 回到原源就读到一把不在自己候选里的 id → 账号漂移（实测复现）。
	SourceID int
	// Fingerprint 会话指纹（空 = 无法识别会话，不做绑定）
	Fingerprint string
	// MsgCount 本次请求的 messages 条数（识别「换了新对话」用）
	//
	// 同一段对话消息数只增不减，新对话一定从少量消息开始；据此判断
	// 指纹相同但其实是新对话的情形（详见 sessionbind.go 的 sessionBindState）。
	MsgCount int
	// Affinity 是否启用会话粘性
	Affinity bool
	// SkipSessionLock 只在本次请求的无响应超时追加轮次中临时打开。
	// 不写回会话配置；换号成功后仍由 onKeySuccess 更新绑定。
	SkipSessionLock bool
	// BoundRoute 选源阶段命中的全局会话绑定（nil = 新会话）
	//
	// 2026-11-30 整改新增：成功写绑定时需要知道「上一代绑定是什么」，
	// 才能正确算出 generation 与迁移原因。放在 ctx 里传递，
	// 避免为了一个只读值再加函数参数（failover 调用链已经很深）。
	BoundRoute *SessionRoute
	// ClientModel 客户端请求的模型名（写绑定时记 LastModel 供审计）
	ClientModel string
	// Exclusive 是否启用密钥独占
	Exclusive bool
	// UserID 调用者用户 id（0 = 超级密钥/未知）
	//
	// 用途：贡献者调用时**优先选中自己贡献的上游密钥**。
	// 不传这个字段的话，贡献者贡献了账号却轮不到自己用，
	// 「免费调用自己的账号」这个权益就形同虚设。
	UserID int
	// SessionID 本次请求归一化会话 ID（显式来源或平台生成；空 = 未携带/未生成）
	SessionID string
	// SessionIDSource 会话 ID 来源（见 SessionSource* 常量）
	SessionIDSource string
}

// AttemptResult 一次上游尝试的结果
type AttemptResult struct {
	OK         bool
	HTTP       int
	Body       []byte
	Error      string
	RetryAfter int
	NoContent  bool
	// Identity 本次尝试的模型身份（可用处回填 BindingID/ProviderID/UpstreamVersion）
	Identity ModelIdentity
	// ProviderID / BindingID / UpstreamVersion 身份关键字段的直接副本（便于日志/审计）
	ProviderID      int
	BindingID       int64
	UpstreamVersion string
	// CapabilitySnapshotID 本次尝试引用的能力快照 id（0=未写/未命中）
	CapabilitySnapshotID int64
	// TrimmedForOverflow 本次是「上游报超限 → 裁掉最旧历史 → 重试成功」的结果
	TrimmedForOverflow bool
	// RequestID 统一请求 ID（observability 中间件生成），与 logs / 响应头闭环
	RequestID string
	// 流式响应体（OK 且 stream 时非 nil）
	StreamBody io.ReadCloser
	Duration   time.Duration
	// Streamed 是否已向客户端输出过内容（流式短路判定用）
	Streamed bool
	// NoResponseTimeout 是拿到 HTTP 响应头之前的超时，尚未向客户端输出任何内容。
	NoResponseTimeout bool

	// LastKey 最后尝试的那个密钥行（失败时也要落日志：否则
	// request_logs 的 source_key_note 恒为空，排查时不知道是哪把 key 挂的）。
	// 只在失败路径使用，成功路径由 FailoverResult.SourceKey 承载。
	LastKey map[string]any

	// LastSource 最后真正失败的那个源：日志与冷却按它记账，避免记成初始选源。
	LastSource map[string]any

	// Payload 实际发往上游的请求体（仅失败时保留，供 payload_log 落盘排查）。
	Payload []byte

	// ClientMessage 可安全返回给 API 调用方的错误消息（脱敏）；Error 只落日志。
	ClientMessage string

	// 三段耗时绝对时间点（落 request_logs 的 recv_at/sent_at/resp_at）。
	// 只有 Duration 总耗时无法区分瓶颈在网络、上游还是自身处理。
	SentAt time.Time
	RespAt time.Time

	// UpstreamCode 上游原样报的业务错误码（日志用，便于对照上游文档）
	//
	// 与 HTTP 状态码互补：Trae 的 4026（上下文超限）、豆包的 710022004
	// （人机验证）、iFlow 的 434（apiKey 无效）都是 HTTP 200 里的业务码，
	// 光看状态码完全分辨不出来。提取逻辑见 upstream_code.go。
	UpstreamCode string

	// UpstreamCodeNorm 归一后的稳定对外错误码（返回客户端用）
	//
	// 上游措辞会变（context_length_exceeded / maximum context length …），
	// 客户端不能跟着漂移，因此对外只给这一组固定值。
	UpstreamCodeNorm string

	// QuotaExhausted 本次失败是否因「上游每日额度耗尽」
	//
	// 单独标记的原因：额度耗尽也用 429 对外（客户端该退避），但**绝不能**
	// 触发源级限流冷却——密钥级已按刷新时刻冷却，源级再锁 60 秒会让
	// 同源其它还有额度的账号被连带跳过（多账号渠道直接少容量）。
	QuotaExhausted bool

	// RiskBlocked 是本地最终闸门结论，不是上游响应；不得冷却账号或换源。
	RiskBlocked bool
	RiskVerdict *risk.Verdict
	RiskBody    map[string]any
	RiskAudited bool
}

// FailoverResult 故障切换最终结果
type FailoverResult struct {
	Client      *Client
	Result      *AttemptResult
	Source      map[string]any
	SourceKey   map[string]any
	Switched    bool
	Model       string
	KeyCooldown bool
	NoCredit    bool

	// 请求三段耗时（毫秒级，落 request_logs 的 recv_at/sent_at/resp_at）。
	// 用于区分「网络慢 / 上游慢 / 我们自己处理慢」——没有这三个点，
	// 日志里只有一个 response_ms 总耗时，出问题无法定位瓶颈在哪一段。
	RecvAt time.Time // 收到客户端请求
	SentAt time.Time // 发出上游请求
	RespAt time.Time // 上游响应返回

	// AttemptBody 本次成功尝试实际使用的请求体（仅 raw 路径填充）。
	//
	// 用途：切换备源后日志与诊断要能反映「这次真正发出去的是什么」，
	// 而不是主源那份——两者可能因预算不同而消息条数不同。
	AttemptBody map[string]any
	// AttemptIdentity 本次成功尝试的模型身份（仅 raw 路径填充）。
	//
	// 用途：落 upstream_model / capability_model_id，使日志能回答
	// 「这个请求在哪个源上用了哪个能力配置」。
	AttemptIdentity ModelIdentity
	// CapabilitySnapshotID 本次成功尝试引用的能力快照 id（0=未写/未命中）
	CapabilitySnapshotID int64

	// IPInfo 本次请求的来源 IP 快照（2026-12-11，见 clientip_info.go）。
	//
	// 由 ProxyWithFailover / ProxyWithFailoverRaw 从 ctx 取出后挂在这里，
	// 使**所有**输出路径（流式/非流式/失败/Anthropic）写日志时都能拿到
	// 同一份快照，不必给每个 finishLog/logFailure 加参数。
	IPInfo IPInfo

	// SessionFP 本次请求的会话指纹（2026-12-15），由转发层从传入的 sess 原样带出。
	//
	// 与 IPInfo 同理：挂在结果上，让每条输出路径写日志时都能拿到，
	// 不必给 finishLog / logFailure 再加两个参数。
	SessionFP       string
	SessionMsgCount int

	// PendingLogID 入口占位行的 request_logs.id（2026-12-16，见 logging_pending.go）
	//
	// 挂在这里与 IPInfo / SessionFP 同理：四条输出路径（chat 成功/失败、流式、
	// Anthropic）写日志时都要用它回填同一行，否则会各插一行、日志页出现重复。
	// 为 0 表示没有占位行，走原来的 INSERT。
	PendingLogID int64

	// RequestID 统一请求 ID（observability 中间件生成）：成功/失败日志都带回写
	RequestID string

	// DispatchDecisionID / DispatchStrategy / SessionID 调度审计字段（新引擎启用时填充）
	DispatchDecisionID int64
	DispatchStrategy   string
	SessionID          string
}

// FailoverMaxSources 备源遍历上限（夹紧 1-8）
func (a *App) FailoverMaxSources() int {
	n := a.SettingInt("failover_max_sources", defaultFailoverMaxSources)
	if n < 1 {
		return 1
	}
	if n > 8 {
		return 8
	}
	return n
}

// RateLimitCodes 该源的限流状态码集合（默认仅 429）
func RateLimitCodes(src map[string]any) map[int]bool {
	raw := strOf(src, "rate_limit_codes")
	if strings.TrimSpace(raw) == "" {
		return map[int]bool{429: true}
	}
	out := map[int]bool{}
	for _, part := range strings.Split(raw, ",") {
		if n, ok := toIntStrict(strings.TrimSpace(part)); ok && n > 0 {
			out[n] = true
		}
	}
	if len(out) == 0 {
		return map[int]bool{429: true}
	}
	return out
}

// ---- 合并自 failover_part2.go ----

// ProxyWithFailover 带故障切换的转发
//
// allowModelSwitch 仅 auto 模式为 true：显式指定模型时绝不偷换模型。
func (a *App) ProxyWithFailover(
	ctx context.Context,
	src map[string]any,
	body map[string]any,
	stream bool,
	clientModel string,
	client *Client,
	tierHint *int,
	allowModelSwitch bool,
	sess sessionIdentity,
) *FailoverResult {
	recvAt := time.Now()
	keys := a.SourceKeysEnabled(intOf(src, "id"))

	bctx := a.buildBindCtx(src, client, sess, clientModel)
	// 预算必须在 bctx 之后算：它要用「会不会切源」来决定等不等，
	// 而会不会切源取决于会话是否已锁定（见 retryDeadlineFor 注释）。
	retryDeadline := a.retryDeadlineFor(src, clientModel, client, keys, bctx)

	var lastFail *AttemptResult

	// 会话是否已锁定某个账号（严格粘性生效的前提）。
	// 详细决策记录已移入知识库与提交说明。
	sessionLocked, _ := a.sessionLockedState(src, bctx, keys)

	// ① 优先源 + ② 多备源遍历
	ipInfo := IPInfoFrom(ctx)
	// 占位行 id（见 logging_pending.go），与 failover_raw.go 同口径挂到结果上
	pendingID := PendingLogIDFrom(ctx)
	reqID := observability.RequestIDFrom(ctx)
	if r := a.fallbackChain(ctx, src, body, stream, clientModel, client, tierHint,
		keys, allowModelSwitch, retryDeadline, bctx, sessionLocked, &lastFail); r != nil {
		r.RecvAt = recvAt
		r.IPInfo = ipInfo
		r.SessionFP, r.SessionMsgCount = sess.Fingerprint, sess.MsgCount
		r.SessionID = sess.SessionID
		r.PendingLogID = pendingID
		r.RequestID = reqID
		return r
	}

	// 全部失败
	failed := buildAllFailedResult(src, lastFail, recvAt, client, clientModel)
	failed.IPInfo = ipInfo
	failed.SessionFP, failed.SessionMsgCount = sess.Fingerprint, sess.MsgCount
	failed.SessionID = sess.SessionID
	failed.PendingLogID = pendingID
	failed.RequestID = reqID
	if a.DispatchEnabled() {
		failed.DispatchDecisionID, failed.DispatchStrategy = a.recordFinalDispatchFailure(
			client, clientModel, tierHint, bctx, src, lastFail)
	}
	return failed
}

// buildAllFailedResult 组装「全部源都失败」的最终结果
// 详细决策记录已移入知识库与提交说明。
func buildAllFailedResult(src map[string]any, lastFail *AttemptResult, recvAt time.Time,
	client *Client, clientModel string) *FailoverResult {

	final := lastFail
	if final == nil {
		final = &AttemptResult{Error: "上游请求失败（无可用密钥）"}
	}
	finalSource := src
	if final.LastSource != nil {
		finalSource = final.LastSource
	}
	return &FailoverResult{
		RecvAt:    recvAt,
		Client:    client,
		Result:    final,
		Source:    finalSource,
		SourceKey: final.LastKey,
		Model:     clientModel,
	}
}

// buildBindCtx 已拆到 failover_bindctx.go（本文件曾 238 行，逼近 240 死线）。
// 改造要点：指纹由调用方用客户端**原始请求**算出后传入，不在此重算。

// retryDeadlineFor 计算本源内挂起等待的截止时刻
// 详细决策记录已移入知识库与提交说明。
func (a *App) retryDeadlineFor(src map[string]any, clientModel string, client *Client, keys []map[string]any, bctx bindCtx) time.Time {
	// 有备源可切时**不等待**：白等十几秒后才发现备源能用，用户体感就是没反应。
	// 详细决策记录已移入知识库与提交说明。
	locked, _ := a.sessionLockedState(src, bctx, keys)
	retryMax := SourceKeyRetryMax
	if !locked {
		if cands := a.SourceCandidates(clientModel, []int{intOf(src, "id")}, SelectCtx{
			KeyType: client.KeyType, UserID: client.UserID, TierMask: &client.EffectiveTierMask, RelayAllowed: client.RelayAllowed, ExtraTierMask: client.ExtraOnlyTierMask(),
		}); len(cands) > 0 {
			retryMax = 0
		}
	}
	if retryMax <= 0 {
		return time.Time{}
	}
	return time.Now().Add(time.Duration(retryMax) * time.Second)
}

// fallbackChain 依次尝试优先源与备源
// 详细决策记录已移入知识库与提交说明。
func (a *App) fallbackChain(ctx context.Context, src, body map[string]any, stream bool,
	clientModel string, client *Client, tierHint *int, keys []map[string]any,
	allowModelSwitch bool, retryDeadline time.Time, bctx bindCtx, sessionLocked bool,
	lastFail **AttemptResult) *FailoverResult {

	// ① 优先源
	if r := a.trySource(ctx, src, body, stream, clientModel, keys, allowModelSwitch, retryDeadline, bctx, lastFail); r != nil {
		a.SourceCooldownClear(intOf(src, "id"))
		r.Client = client
		if a.DispatchEnabled() {
			a.recordDispatchSuccess(client, clientModel, tierHint, bctx, r)
		}
		return r
	}

	// ② 多备源遍历
	if sessionLocked {
		log.Printf("会话锁定: key=%d src=%d fp=%s 主源失败且已锁定账号，跳过备源（不换账号）",
			bctx.ClientKeyID, bctx.SourceID, TruncRunes(bctx.Fingerprint, 8))
		return nil
	}
	if r := a.tryBackups(ctx, src, body, stream, clientModel, client, tierHint, bctx, lastFail); r != nil {
		r.Client = client
		return r
	}
	return nil
}

// ---- 合并自 failover_part3.go ----

// trySource 尝试一个源直到彻底失败
func (a *App) trySource(
	ctx context.Context,
	src map[string]any,
	body map[string]any,
	stream bool,
	clientModel string,
	keys []map[string]any,
	allowModelSwitch bool,
	retryDeadline time.Time,
	bctx bindCtx,
	lastFail **AttemptResult,
) *FailoverResult {
	*lastFail = nil // 失败结果只反映本源，避免沿用上一个源的错误去标记冷却

	r := a.trySourceKeys(ctx, src, keys, body, stream, clientModel, bctx, lastFail, retryDeadline)
	if r != nil {
		return r
	}

	// 同源换模型：仅 auto 模式
	if allowModelSwitch {
		for _, alt := range sourceOtherModels(src, clientModel) {
			altBody := copyMap(body)
			altBody["model"] = a.UpstreamModelFor(src, alt)
			r := a.trySourceKeys(ctx, src, keys, altBody, stream, clientModel, bctx, lastFail, retryDeadline)
			if r != nil {
				r.Switched = true
				r.Model = alt
				return r
			}
		}
	}

	// 密钥级冷却/积分用完导致本轮没真正打上游：不延长源级冷却
	if *lastFail != nil && ((*lastFail).NoContent || (*lastFail).RetryAfter > 0 && (*lastFail).HTTP == 429) {
		// 仅作说明：下面按具体错误决定是否冷却
	}
	if fail := *lastFail; fail != nil && fail.HTTP == 429 && fail.RetryAfter > 0 {
		// 本轮的 429 已在上面被 key 级冷却吸收，这里不额外冷却源
	}

	// 源彻底失败：限流/401/403/5xx 才冷却；400 参数错、http=0 网络错不冷却
	a.cooldownOnFailure(src, *lastFail)
	return nil
}

// tryBackups 多备源遍历
func (a *App) tryBackups(
	ctx context.Context,
	src map[string]any,
	body map[string]any,
	stream bool,
	clientModel string,
	client *Client,
	tierHint *int,
	bctx bindCtx,
	lastFail **AttemptResult,
) *FailoverResult {
	tried := []int{intOf(src, "id")}
	max := a.FailoverMaxSources()

	for len(tried) <= max {
		var next map[string]any
		if a.DispatchEnabled() {
			// 新引擎：失败后按 ExcludeIDs 累积重新调度并写入 100% 失败决策。
			next = a.dispatchNextSource(client, clientModel, tierHint, bctx, tried)
		} else {
			// 必须把 tierHint 传下去：主源是按「显式档位前缀」选的（如「高级/deepseek-flash」），
			// 详细决策记录已移入知识库与提交说明。
			cands := a.SourceCandidates(clientModel, tried, SelectCtx{
				KeyType: client.KeyType, UserID: client.UserID, TierMask: &client.EffectiveTierMask, RelayAllowed: client.RelayAllowed, ExtraTierMask: client.ExtraOnlyTierMask(),
				TierHint: tierHint,
			})
			if len(cands) == 0 {
				break
			}
			next = cands[0]
		}
		if next == nil {
			break
		}
		tried = append(tried, intOf(next, "id"))

		backupBody := copyMap(body)
		backupBody["model"] = a.UpstreamModelFor(next, clientModel)
		keys := a.SourceKeysEnabled(intOf(next, "id"))

		// 备源必须用自己的 SourceID 重算 bindCtx（2026-11-23 修复）：
		// 详细决策记录已移入知识库与提交说明。
		nextBctx := bctx
		nextBctx.SourceID = intOf(next, "id")

		// 备源不等待（retryDeadline 零值）
		r := a.trySource(ctx, next, backupBody, stream, clientModel, keys, false, time.Time{}, nextBctx, lastFail)
		if r != nil {
			a.SourceCooldownClear(intOf(next, "id"))
			r.Switched = true
			if r.Model == "" {
				r.Model = clientModel
			}
			return r
		}
	}
	return nil
}

// ---- 合并自 failover_part4.go ----

// trySourceKeys 尝试源内所有密钥（随机起始、429 挂起重试）
// 详细决策记录已移入知识库与提交说明。
func (a *App) trySourceKeys(
	ctx context.Context,
	src map[string]any,
	keys []map[string]any,
	body map[string]any,
	stream bool,
	clientModel string,
	bctx bindCtx,
	lastFail **AttemptResult,
	retryDeadline time.Time,
) *FailoverResult {
	// 无密钥：回退到老库 api_key 字段（不重试）
	if len(keys) == 0 {
		return a.tryLegacyAPIKey(ctx, src, body, stream, lastFail)
	}

	retryRound := 0
	timeoutFailoverDone := false
	for {
		// 客户端已断开：停止挂起
		select {
		case <-ctx.Done():
			return nil
		default:
		}

		// 本轮候选遍历（洗牌 / 会话锁定 / 单密钥尝试）
		firstResult, tried, st, passFail, roundCodes := a.runOneRound(ctx, src, keys, body, stream, clientModel, bctx)
		if firstResult != nil {
			return firstResult
		}

		// 无响应超时（通常是流式响应头迟迟不返回）后，重试预算可能已被
		// 等待耗尽；若会话又固定在坏账号上，旧链路会直接失败。这里额外给
		// 一轮机会：临时解除本次请求的账号锁定，让其它未冷却账号参与。
		// 整个请求只追加一轮，避免多个账号连续超时时无限循环；成功后仍更新绑定。
		if !timeoutFailoverDone && allowTimeoutFailover(src, stream) &&
			passFail != nil && passFail.NoResponseTimeout {
			hasAlternative := false
			for _, k := range keys {
				if skip, _ := a.keySkippable(src, k); skip == nil {
					hasAlternative = true
					break
				}
			}
			if hasAlternative {
				timeoutFailoverDone = true
				bctx.SkipSessionLock = true
				continue
			}
		}

		// 本轮收尾：全部冷却 / 汇总失败文案
		if a.settleRound(src, body, keys, clientModel, stream, tried, st, passFail, lastFail) {
			return nil
		}

		// 「本轮一个请求都没发出」：全部密钥在冷却中。
		// 详细决策记录已移入知识库与提交说明。
		if tried == 0 {
			if !a.suspendNoKeyRound(ctx, keys, passFail, st, retryDeadline, &retryRound) {
				return nil
			}
			continue
		}

		// 挂起重试
		if !a.suspendAndRetry(ctx, keys, passFail, st, tried, roundCodes, retryDeadline, &retryRound) {
			return nil
		}
	}
}

// suspendAndRetry 挂起等待后决定是否继续下一轮
//
// 返回 true 表示应 continue（进入下一轮），false 表示调用方应 return nil。
func (a *App) suspendAndRetry(ctx context.Context, keys []map[string]any, passFail *AttemptResult,
	st keySkipState, tried int, roundCodes []int, retryDeadline time.Time, retryRound *int) bool {

	if !shouldRetryRound(tried, roundCodes, retryDeadline) {
		return false
	}
	remaining := int(time.Until(retryDeadline).Seconds())
	if remaining <= 0 {
		return false
	}
	*retryRound++
	wait := a.roundRetryWait(keys, passFail, *retryRound)
	// 额度耗尽/积分用完这类「等到明天才恢复」的冷却：挂起期间不会恢复，
	// 详细决策记录已移入知识库与提交说明。
	if st.quotaHits > 0 && st.candTotal > 0 && st.quotaHits >= st.candTotal {
		return false
	}
	if wait > remaining {
		wait = remaining
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(time.Duration(wait) * time.Second):
	}
	return true
}

// runOneRound 遍历一遍本轮候选密钥
//
// 返回 (提前成功的最终结果, 本轮统计)。若 firstResult 非空，调用方应立即返回它
// （成功 / 400 短路 / 流式已输出三种情况都算「本轮定局」）。
func (a *App) runOneRound(ctx context.Context, src map[string]any, keys []map[string]any, body map[string]any,
	stream bool, clientModel string, bctx bindCtx) (*FailoverResult, int, keySkipState, *AttemptResult, []int) {

	cand := a.prepareKeyCandidates(src, keys, bctx)

	tried := 0
	// candTotal 记「本轮实际参与判定的候选数」而不是 keys 总数：
	// 会话锁定时候选只有一个，此时「全部账号积分用完」的说法必须基于这一个，
	// 不能拿整源 11 个账号去比对（否则永远判不出「全部」，文案会变得模棱两可）。
	st := keySkipState{candTotal: len(cand.shuffled)}
	var passFail *AttemptResult
	var roundCodes []int
	netFail := 0
	useDispatch := a.DispatchEnabled()
	order := cand.shuffled
	var dispatchFailed []int

	for i := 0; i < len(order); i++ {
		if useDispatch {
			// 新引擎：按已失败账号集合重排剩余账号（ExcludeAccountIDs 累积），失败后写决策。
			reordered, dec := a.dispatchOrderKeys(src, keys, order[i:], bctx, clientModel, dispatchFailed)
			if len(reordered) == len(order[i:]) {
				copy(order[i:], reordered)
				if len(dispatchFailed) > 0 {
					dec.Failed = true
					a.WriteDispatchDecision(a.dispatchOrderRequest(bctx, clientModel, dispatchFailed, intOf(src, "id")), dec)
				}
			}
		}
		sk := order[i]
		// 跳过判定：连续失败降级 / 限流冷却 / 额度耗尽 / 积分用完
		if skip, skipWhy := a.keySkippable(src, sk); skip != nil {
			st.record(skipWhy)
			if passFail == nil {
				passFail = skip
			}
			continue
		}

		// 单密钥尝试（含租约、400 降级重试）
		at, outcome := a.tryOneKey(ctx, src, sk, body, stream, clientModel, bctx, cand.lockedKeyID)
		if outcome == outcomeFailed && at != nil && at.HTTP == 429 &&
			at.Error == "该账号正在处理其它请求（密钥独占中）" {
			st.skipCnt++
			st.skipBusy++
			if passFail == nil {
				passFail = at
			}
			continue
		}
		if at == nil {
			// 密钥解密失败：不计入 tried，继续下一把
			continue
		}

		tried++

		// 结果分发（见 dispatchOutcome）
		var done *FailoverResult
		var stop bool
		done, stop, passFail = a.dispatchOutcome(src, sk, at, outcome, passFail, &st, &roundCodes, &netFail)
		if done != nil {
			return done, tried, st, passFail, roundCodes
		}
		if useDispatch && at != nil {
			dispatchFailed = append(dispatchFailed, intOf(sk, "id"))
		}
		if stop {
			break
		}
	}
	return nil, tried, st, passFail, roundCodes
}

// ---- 合并自 failover_part4_part2.go ----

// 本文件由 failover_part4.go 按职责拆分而来（原文件超 200 行硬上限）。

// settleRound 一轮结束后的收尾处理
//
// 返回 true 表示已产出终态（调用方应 return nil）。
func (a *App) settleRound(src, body map[string]any, keys []map[string]any, clientModel string,
	stream bool, tried int, st keySkipState, passFail *AttemptResult, lastFail **AttemptResult) bool {

	// 本轮没有任何密钥真正发出请求（全部在冷却中）
	//
	// finishRoundNoTried 返回 true 表示「不可等待的终态」（额度耗尽/积分用完），
	// 返回 false 表示「可等待」——此时 passFail 已填好文案与 Retry-After，
	// 由 trySourceKeys 决定是否挂起（见 failover_nokey_wait.go）。
	if tried == 0 && st.skipCnt > 0 && passFail != nil {
		return a.finishRoundNoTried(src, keys, clientModel, st, passFail, lastFail)
	}
	// 汇总本轮结果
	if passFail != nil {
		*lastFail = passFail
		if tried > 0 {
			a.buildRoundFailMessage(src, body, keys, clientModel, stream, tried, st, passFail)
		}
	}
	return false
}

// dispatchOutcome 按单密钥尝试的分类更新本轮状态
// 详细决策记录已移入知识库与提交说明。
func (a *App) dispatchOutcome(src, sk map[string]any, at *AttemptResult, outcome keyAttemptOutcome,
	passFail *AttemptResult, st *keySkipState, roundCodes *[]int, netFail *int) (*FailoverResult, bool, *AttemptResult) {

	switch outcome {
	case outcomeOK, outcomeClientFault, outcomeStreamOK:
		return &FailoverResult{Result: at, Source: src, SourceKey: sk}, false, passFail
	case outcomeQuota, outcomeRateLimited:
		passFail = at
		passFail.QuotaExhausted = true
		passFail.LastKey = sk
		passFail.LastSource = src
		*roundCodes = append(*roundCodes, at.HTTP)
		st.quotaHits++
		return nil, false, passFail
	case outcomeSourceReject:
		// 本源按内容/渠道策略拒绝了这条请求：同源换号必然同样被拒（判据是内容
		// 而不是账号），所以停掉本源剩余密钥、把失败交给外层换源。
		//
		// **不给密钥冷却**：账号本身没问题，冷却它等于冤枉一个干净账号。
		passFail = at
		passFail.LastKey = sk
		passFail.LastSource = src
		*roundCodes = append(*roundCodes, at.HTTP)
		return nil, true, passFail
	}

	passFail = at
	// 记住最后一次真正发出请求的密钥：失败落日志时要写进
	// request_logs.source_key_id / source_key_note，否则排查时
	// 只知道「源内 N 个密钥均失败」，不知道是哪把 key。
	passFail.LastKey = sk
	// 同时记住「最后失败在哪个源」：failover 可能已换到备源，
	// 而落库用的 Source 是初始选源，不记这个就会张冠李戴（见字段注释）。
	passFail.LastSource = src
	*roundCodes = append(*roundCodes, at.HTTP)

	// 连续 2 个 key 无 HTTP 响应：整条源可能有问题，停止本轮
	if at.HTTP == 0 {
		*netFail++
	} else {
		*netFail = 0
	}
	if *netFail >= 2 {
		passFail.Error += "（连续 2 个密钥均无响应，已停止重试本源的其余密钥）"
		return nil, true, passFail
	}
	return nil, false, passFail
}

// record 累加一次跳过统计（why 取值见 keySkippable）
func (s *keySkipState) record(why string) {
	s.skipCnt++
	switch why {
	case "degraded":
		s.skipDegraded++
	case "cooling":
		s.skipCooling++
	case "quota":
		s.quotaHits++
	case "ncredit":
		// 积分用完与额度耗尽同属「等到某个时刻才恢复」的长冷却：
		// 都记进 quotaHits，让挂起重试逻辑别白等 55 秒（见 suspendAndRetry）。
		s.skipNoCredit++
		s.quotaHits++
	}
}

// ---- 合并自 failover_part5.go ----

// 单次上游请求的发送与结果组装（故障切换数据面的最热路径）。
//
// 从 failover_part5.go 拆出（该文件原 201 行）。拆分依据：本文件只负责「把一次请求
// 真的发出去并把结果整理成 AttemptResult」；失败后的源级冷却策略（冷却多久、锁不锁整源）
// 在 failover_cooldown.go——「怎么发」与「坏了怎么罚」是两套独立的判定。

// attempt 单次上游请求
// firstKeyID 取密钥列表首项的 id（仅用于诊断日志；空列表返回 0）
func firstKeyID(keys []map[string]any) int {
	if len(keys) == 0 {
		return 0
	}
	return intOf(keys[0], "id")
}

func (a *App) attempt(ctx context.Context, src map[string]any, sk map[string]any, keyPlain string, body map[string]any, stream bool) *AttemptResult {
	// 源级分钟限流计数：**只在这里计数**，这是唯一真正发往上游的出口。
	// 详细决策记录已移入知识库与提交说明。
	if sk != nil {
		src = copyMap(src)
		src["_key_id"] = intOf(sk, "id")
	}
	// 会话上下文（归一化会话 ID + 客户端密钥 id）注入本次尝试的源副本，
	// 供支持旧会话接续的反代渠道（WorkBuddy 等）派生稳定会话标识。
	if sid := SessionIDFromContext(ctx); sid != "" {
		src = copyMap(src)
		src["_session_id"] = sid
		src["_client_key_id"] = ClientKeyIDFromContext(ctx)
	}
	reqID := observability.RequestIDFrom(ctx)
	up, err := a.BuildRequest(src, keyPlain, body, stream)
	if err != nil {
		return &AttemptResult{Error: err.Error(), RequestID: reqID}
	}
	// 协议构建后再检查一次，直接看**最终序列化字节**：字段转换、工具调用
	// 注入与私有协议编码都发生在这里，只看 body map 会漏掉真正发出去的内容。
	// 本地拦截不计源请求速率、不增加上游尝试次数，也绝不进入 ForwardOnceCtx。
	// agent-v3 请求体是 AES-GCM 密文，风控改看原始请求体（已含全部用户输入与工具声明）
	riskPayload := up.Payload
	if up.A3 != nil {
		riskPayload = nil
	}
	if verdict := a.RiskAssess(ctx, src, sk, body, riskPayload, strOf(src, "protocol")); verdict != nil &&
		verdict.Action == risk.ActionBlock {
		return &AttemptResult{OK: false, HTTP: 451, RiskBlocked: true, RiskVerdict: verdict, RiskBody: body,
			UpstreamCodeNorm: "content_blocked", ClientMessage: ModerationBlockMessageFor(RiskScopeFromContext(ctx).AutoBan),
			Error: "本地最终请求内容判定拦截，未发送上游", RequestID: reqID}
	}
	a.RateHitSource(intOf(src, "id"))
	// 尝试计数（2026-11-30 修复 P0-4）：必须在真正发出请求前累加。
	// 详细决策记录已移入知识库与提交说明。
	attemptCount(ctx)
	sentAt := time.Now()
	// 占位日志行补「真正发出上游」的时刻（见 logging_pending.go）：
	// 放在这里而不是调用方，是因为切源重试会多次走到这里，最终一次才是
	// 「真正的发送时间」；调用方拿不到每次尝试的时刻。
	a.MarkLogSent(PendingLogIDFrom(ctx), sentAt)
	res := a.ForwardOnceCtx(ctx, src, up, stream)
	// WorkBuddy 401/403 兜底刷新（2026-12-04）：
	// WorkBuddyNeedsRefresh 依赖 expiresAtMs，旧凭据可能没有这个字段，
	// 401 时不会主动刷新，只会把账号冷却 60 秒。这里在真正拿到 401/403
	// 后先用 refreshToken 换新 token，再重试一次；刷新失败才走冷却。
	if (res.HTTP == 401 || res.HTTP == 403) && strOf(src, "protocol") == "workbuddy" {
		if fresh := a.workbuddyRetryCredential(src, keyPlain); fresh != "" {
			if up2, err2 := a.BuildRequest(src, fresh, body, stream); err2 == nil {
				if verdict := a.RiskAssess(ctx, src, sk, body, up2.Payload, strOf(src, "protocol")); verdict != nil &&
					verdict.Action == risk.ActionBlock {
					return &AttemptResult{OK: false, HTTP: 451, RiskBlocked: true, RiskVerdict: verdict, RiskBody: body,
						UpstreamCodeNorm: "content_blocked", ClientMessage: ModerationBlockMessageFor(RiskScopeFromContext(ctx).AutoBan),
						Error: "刷新凭据重试前的本地内容判定拦截，未发送上游", RequestID: reqID}
				}
				keyPlain = fresh
				up = up2
				attemptCount(ctx)
				sentAt = time.Now()
				a.MarkLogSent(PendingLogIDFrom(ctx), sentAt)
				res = a.ForwardOnceCtx(ctx, src, up2, stream)
			}
		}
	}
	// Qoder 10605 排队：轮询 queue/status 等放行后重试，不把 429 甩给客户端。
	if strOf(src, "protocol") == "qoder" {
		if res2, up2, ok := a.qoderQueueRetry(ctx, src, keyPlain, body, stream, up, res); ok {
			up, res = up2, res2
			attemptCount(ctx)
			sentAt = time.Now()
			a.MarkLogSent(PendingLogIDFrom(ctx), sentAt)
		}
	}
	// 新通道响应翻译成旧 Trae 事件，后续 TraeStreamConverter / 聚合器无需改动
	if up.A3 != nil && res != nil && res.HTTP >= 200 && res.HTTP < 300 {
		if res.StreamBody != nil {
			res.StreamBody = newTraeA3StreamReader(res.StreamBody, up.A3.Allowed)
		} else if len(res.Body) > 0 {
			res.Body = []byte(traeA3TranslateAll(string(res.Body), up.A3.Allowed))
		}
	}
	respAt := time.Now()
	at := &AttemptResult{
		RequestID:  reqID,
		OK:         res.Err == nil && res.HTTP >= 200 && res.HTTP < 300,
		HTTP:       res.HTTP,
		Body:       res.Body,
		RetryAfter: res.RetryAfter,
		Duration:   res.Duration,
		SentAt:     sentAt,
		RespAt:     respAt,
	}
	// 保留实际发往上游的请求体，供 payload_log 落盘排查。
	// 详细决策记录已移入知识库与提交说明。
	if !at.OK || a.PayloadLogEnabled() {
		// Trae agent-v3 的请求体是 AES-GCM 密文，日志里存明文便于排查
		// （仅影响落日志的副本，不动发往上游的字节）。
		if up.A3 != nil {
			if plain := traeA3Decrypt(string(up.Payload), up.A3.Pin, up.A3.RequestedAt); plain != nil {
				at.Payload = plain
			} else {
				at.Payload = up.Payload
			}
		} else {
			at.Payload = up.Payload
		}
	}
	if res.Err != nil {
		at.Error = res.Err.Error()
		at.OK = false
		// 只有「还没拿到 HTTP 响应」的超时允许追加一轮换号。
		// 响应体读取中途出错时 res.HTTP 已非 0，且可能已经输出内容，绝不能重发。
		at.NoResponseTimeout = res.HTTP == 0 && isNoResponseTimeout(res.Err)
	}
	// 上游业务码：只有失败时才解析（成功响应的 body 里也有 code 字段，
	// 但那是正常响应结构，解析它没有意义且会误判）。
	// 首字节/总时长超时没有上游响应体，对外统一归 upstream_timeout。
	if !at.OK {
		at.UpstreamCode, at.UpstreamCodeNorm = UpstreamCodePair(res.Body)
		if at.UpstreamCodeNorm == "" && isTimeoutFailure(res.Err) {
			at.UpstreamCodeNorm = CodeUpstreamTimeout
		}
	}
	if res.StreamBody != nil {
		at.StreamBody = res.StreamBody
		// 2xx 但流式尚未产出：由上层读取时再判定 no_content
		// （见 httpsrv 的 streamNoContent：流读完后才知道有没有内容）
	}
	// 非流式 2xx 但响应体 0 字节：置 NoContent，让换号/换源逻辑生效
	// （见 no_content.go 的文件头说明）。
	markEmptyNonStreamBody(at, stream)
	return at
}
