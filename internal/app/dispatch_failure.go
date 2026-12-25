// 失败策略表：错误类别 × 动作（重试/换账号/换渠道/换供应商/熔断计数/冷却/计费/告警）。
package app

import (
	"math/rand"
	"sort"
	"strings"
	"time"
)

// ---- 失败策略表 ----

// 错误类别（机器可读，对应计划书 §6.1 十类）
const (
	FailureConnect           = "connect"
	FailureAuth              = "auth"
	FailureAccountExpired    = "account_expired"
	FailureRateLimit         = "rate_limit"
	FailureQuota             = "quota"
	FailureServer            = "server"
	FailureTimeout           = "timeout"
	FailureStreamInterrupted = "stream_interrupted"
	FailureClientReject      = "client_reject"
	FailureBadResponse       = "bad_response"
	FailureUnknown           = "unknown"
)

// 冷却动作
const (
	CooldownNone          = "none"
	CooldownKey           = "key"
	CooldownSourceBackoff = "source_backoff"
	CooldownSourceLong    = "source_long"
	CooldownQuota         = "quota"
	CooldownMarkExpired   = "mark_expired"
)

// 告警动作
const (
	AlertNone       = "none"
	AlertAccumulate = "accumulate"
	AlertYes        = "yes"
)

// FailurePolicy 单类错误的动作表（§6.2）；流式已输出时所有「换」动作一律禁止。
type FailurePolicy struct {
	Kind           string
	Retry          bool
	SwitchAccount  bool
	SwitchChannel  bool
	SwitchProvider bool
	CircuitCount   bool
	CircuitScope   string
	Cooldown       string
	Bill           bool
	Alert          string
}

// FailurePolicyFor 按错误类别取策略；未知类别返回保守策略（不重试/不换/不冷却）。
func FailurePolicyFor(kind string) FailurePolicy {
	k := strings.ToLower(strings.TrimSpace(kind))
	switch k {
	case FailureConnect:
		return FailurePolicy{Kind: k, Retry: true, SwitchAccount: true, SwitchChannel: true, SwitchProvider: true,
			CircuitCount: true, CircuitScope: "channel", Cooldown: CooldownNone, Alert: AlertAccumulate}
	case FailureAuth:
		return FailurePolicy{Kind: k, SwitchAccount: true, SwitchChannel: true, SwitchProvider: true,
			CircuitCount: true, CircuitScope: "channel", Cooldown: CooldownSourceLong, Alert: AlertYes}
	case FailureAccountExpired:
		return FailurePolicy{Kind: k, SwitchAccount: true, SwitchChannel: true,
			Cooldown: CooldownMarkExpired, Alert: AlertAccumulate}
	case FailureRateLimit:
		return FailurePolicy{Kind: k, Retry: true, SwitchAccount: true, SwitchChannel: true,
			CircuitCount: true, CircuitScope: "account", Cooldown: CooldownKey, Alert: AlertNone}
	case FailureQuota:
		return FailurePolicy{Kind: k, SwitchAccount: true, SwitchChannel: true,
			Cooldown: CooldownQuota, Alert: AlertAccumulate}
	case FailureServer:
		return FailurePolicy{Kind: k, Retry: true, SwitchAccount: true, SwitchChannel: true, SwitchProvider: true,
			CircuitCount: true, CircuitScope: "channel", Cooldown: CooldownSourceBackoff, Alert: AlertAccumulate}
	case FailureTimeout:
		return FailurePolicy{Kind: k, Retry: true, SwitchAccount: true, SwitchChannel: true, SwitchProvider: true,
			CircuitCount: true, CircuitScope: "channel", Cooldown: CooldownNone, Alert: AlertAccumulate}
	case FailureStreamInterrupted:
		return FailurePolicy{Kind: k, CircuitCount: true, CircuitScope: "channel", Cooldown: CooldownNone, Bill: true, Alert: AlertAccumulate}
	case FailureClientReject:
		return FailurePolicy{Kind: k, Cooldown: CooldownNone, Alert: AlertNone}
	case FailureBadResponse:
		return FailurePolicy{Kind: k, SwitchAccount: true, SwitchChannel: true,
			CircuitCount: true, CircuitScope: "channel", Cooldown: CooldownNone, Alert: AlertYes}
	}
	return FailurePolicy{Kind: FailureUnknown, Cooldown: CooldownNone, Alert: AlertNone}
}

// FailureSwitchAllowed 流式已输出后禁止换账号/换渠道/重试（计划书 :1424）。
func FailureSwitchAllowed(p FailurePolicy, streamed bool) bool {
	if streamed {
		return false
	}
	return p.SwitchAccount || p.SwitchChannel || p.SwitchProvider || p.Retry
}

// ---- 错误归类 ----

// classifyDispatchFailure 归类一次上游失败：流式已输出优先，额度先于限流。
func (a *App) classifyDispatchFailure(src, sk map[string]any, at *AttemptResult, streamed bool) string {
	if at == nil {
		return FailureUnknown
	}
	if streamed || at.Streamed {
		return FailureStreamInterrupted
	}
	if at.RiskBlocked {
		return FailureClientReject
	}
	if a != nil && accountExpiredNow(sk, a.Now()) {
		return FailureAccountExpired
	}
	code := at.HTTP
	if code == 0 {
		if at.NoResponseTimeout || dispatchErrorLooksTimeout(at.Error) {
			return FailureTimeout
		}
		return FailureConnect
	}
	if QuotaExhausted(src, code, at.Body) || at.QuotaExhausted {
		return FailureQuota
	}
	if code == 400 || code == 413 || code == 422 {
		return FailureClientReject
	}
	if code == 401 || code == 403 {
		return FailureAuth
	}
	if code == 429 || RateLimitCodes(src)[code] {
		return FailureRateLimit
	}
	if code >= 500 {
		return FailureServer
	}
	if code >= 200 && code < 300 {
		return FailureBadResponse
	}
	if code >= 400 {
		return FailureServer
	}
	return FailureUnknown
}

// accountExpiredNow 账号 expires_at 是否已到期（缺失/非法返回 false）。
func accountExpiredNow(sk map[string]any, now time.Time) bool {
	if sk == nil {
		return false
	}
	exp := AccountLimitsFromRow(sk).ExpiresAt
	if exp == nil {
		return false
	}
	t, ok := parseExpiresAtTime(*exp)
	return ok && !t.After(now)
}

// dispatchErrorLooksTimeout 文本错误是否像超时（区分 timeout 与 connect）。
func dispatchErrorLooksTimeout(msg string) bool {
	low := strings.ToLower(msg)
	return strings.Contains(low, "timeout") || strings.Contains(low, "timed out") ||
		strings.Contains(low, "deadline exceeded")
}

// ---- failover 接线 ----

// dispatchFailoverRequest 由 failover 上下文构造重新调度请求（ExcludeIDs 累积）。
func (a *App) dispatchFailoverRequest(client *Client, model string, tierHint *int, bctx bindCtx,
	tried, excludedAccounts []int) DispatchRequest {
	req := DispatchRequest{
		PublicModel: model, ClientKeyID: bctx.ClientKeyID, UserID: bctx.UserID,
		Fingerprint: bctx.Fingerprint, MsgCount: bctx.MsgCount, TierHint: tierHint,
		ExcludeIDs:        append([]int(nil), tried...),
		ExcludeAccountIDs: append([]int(nil), excludedAccounts...),
		IsRetry:           len(tried) > 0 || len(excludedAccounts) > 0,
	}
	if client != nil {
		if client.UserID != nil {
			req.UserID = *client.UserID
		}
		req.KeyType = client.KeyType
		tm := client.EffectiveTierMask
		req.TierMask = &tm
		req.RelayAllowed = client.RelayAllowed
		req.ExtraTierMask = client.ExtraOnlyTierMask()
	}
	return req
}

// dispatchOrderRequest 单渠道账号重排请求（无需 client，档位按超级密钥放行本渠道）。
func (a *App) dispatchOrderRequest(bctx bindCtx, model string, excludedAccounts []int, channelID int) DispatchRequest {
	return DispatchRequest{
		PublicModel: model, ClientKeyID: bctx.ClientKeyID, UserID: bctx.UserID,
		Fingerprint: bctx.Fingerprint, MsgCount: bctx.MsgCount,
		ExcludeAccountIDs: append([]int(nil), excludedAccounts...),
		ForceChannelID:    channelID,
		IsRetry:           len(excludedAccounts) > 0,
	}
}

// dispatchNextSource 渠道失败后按新引擎重新调度下一渠道（ExcludeIDs 累积，失败 100% 审计）。
func (a *App) dispatchNextSource(client *Client, model string, tierHint *int, bctx bindCtx, tried []int) map[string]any {
	req := a.dispatchFailoverRequest(client, model, tierHint, bctx, tried, nil)
	dec := a.Dispatch(req)
	dec.Failed = true
	a.WriteDispatchDecision(req, dec)
	if dec.Chosen == nil {
		return nil
	}
	return dec.Chosen.Source
}

// dispatchOrderKeys 新引擎对单渠道账号重新调度排序；返回与 remaining 等长的重排密钥。
func (a *App) dispatchOrderKeys(src map[string]any, keys, remaining []map[string]any, bctx bindCtx,
	model string, excluded []int) ([]map[string]any, DispatchDecision) {
	chID := intOf(src, "id")
	req := a.dispatchOrderRequest(bctx, model, excluded, chID)
	ctx := &DispatchContext{
		App: a, Req: req, Config: a.dispatchConfig(),
		Sources:  []map[string]any{src},
		Accounts: map[int][]map[string]any{chID: keys},
		Rand:     rand.New(rand.NewSource(time.Now().UnixNano())),
		Now:      a.Now(),
	}
	dec := a.runDispatch(ctx)
	if len(remaining) < 2 {
		return remaining, dec
	}
	rank := make(map[int]int, len(dec.Candidates))
	for i, c := range dec.Candidates {
		rank[c.AccountID] = i
	}
	out := append([]map[string]any(nil), remaining...)
	sort.SliceStable(out, func(i, j int) bool {
		ri, oki := rank[intOf(out[i], "id")]
		rj, okj := rank[intOf(out[j], "id")]
		if oki != okj {
			return oki
		}
		if oki && ri != rj {
			return ri < rj
		}
		return false
	})
	return out, dec
}

// recordDispatchSuccess 成功请求按采样写调度决策并回填结果字段（失败请求 100% 另写）。
func (a *App) recordDispatchSuccess(client *Client, model string, tierHint *int, bctx bindCtx, r *FailoverResult) {
	if r == nil || r.Source == nil {
		return
	}
	if !dispatchAuditSampled(false, a.DispatchAuditSample(), dispatchAuditRoll()) {
		return
	}
	req := a.dispatchFailoverRequest(client, model, tierHint, bctx, nil, nil)
	req.RequestID = r.RequestID
	if req.Fingerprint == "" && r.SessionFP != "" {
		req.Fingerprint = r.SessionFP
		req.MsgCount = r.SessionMsgCount
	}
	dec := a.Dispatch(req)
	actual := &DispatchChoice{
		ProviderID: intOf(r.Source, "provider_id"), ChannelID: intOf(r.Source, "id"),
		Source: r.Source,
	}
	if r.SourceKey != nil {
		actual.AccountID = intOf(r.SourceKey, "id")
		actual.AccountKey = keyAccountKey(r.SourceKey)
		actual.Account = r.SourceKey
	}
	if dec.Chosen != nil {
		actual.UpstreamModel = dec.Chosen.UpstreamModel
		actual.Strategy = dec.Chosen.Strategy
	}
	dec.Chosen = actual
	if dec.UpstreamModel == "" {
		dec.UpstreamModel = actual.UpstreamModel
	}
	r.DispatchDecisionID = a.writeDispatchDecision(req, dec, true)
	r.DispatchStrategy = dec.Strategy
	r.SessionID = req.SessionID
}

// recordDispatchFailureSignals 按失败策略表记录熔断计数，并返回策略供 failover 决策。
func (a *App) recordDispatchFailureSignals(src, sk map[string]any, at *AttemptResult, streamed bool) FailurePolicy {
	kind := a.classifyDispatchFailure(src, sk, at, streamed)
	p := FailurePolicyFor(kind)
	if !p.CircuitCount {
		return p
	}
	switch p.CircuitScope {
	case "provider":
		if pid := intOf(src, "provider_id"); pid > 0 {
			a.CircuitRecordFailure("provider", pid, kind)
		}
	case "account":
		if sk != nil {
			a.CircuitRecordFailure("account", intOf(sk, "id"), kind)
		}
	default:
		if src != nil {
			a.CircuitRecordFailure("channel", intOf(src, "id"), kind)
		}
	}
	return p
}

// recordFinalDispatchFailure 全部失败时写一条失败决策（100% 审计），
// 记录候选与排除原因；失败请求的 Chosen 置空（未被采用的候选不算选择）。
func (a *App) recordFinalDispatchFailure(client *Client, model string, tierHint *int, bctx bindCtx,
	src map[string]any, lastFail *AttemptResult) (int64, string) {
	tried := make([]int, 0, 2)
	if id := intOf(src, "id"); id > 0 {
		tried = append(tried, id)
	}
	excludedAccounts := make([]int, 0, 1)
	if lastFail != nil {
		if lastFail.LastSource != nil {
			if id := intOf(lastFail.LastSource, "id"); id > 0 && (len(tried) == 0 || tried[0] != id) {
				tried = append(tried, id)
			}
		}
		if lastFail.LastKey != nil {
			if id := intOf(lastFail.LastKey, "id"); id > 0 {
				excludedAccounts = append(excludedAccounts, id)
			}
		}
	}
	req := a.dispatchFailoverRequest(client, model, tierHint, bctx, tried, excludedAccounts)
	dec := a.Dispatch(req)
	dec.Failed = true
	dec.Chosen = nil
	dec.Reason = "failed:" + dec.Reason
	id := a.WriteDispatchDecision(req, dec)
	return id, dec.Strategy
}
