// 调度上下文与依赖桥接：DispatchContext/StrategyConfig 注入、依赖 nil 安全回退与 App 侧包装。
package app

import (
	"math/rand"
	"time"
)

// ---- 上下文与可注入依赖 ----

// DispatchHooks 可注入依赖（测试离线替身；nil 项回退 App 真实实现）。
type DispatchHooks struct {
	SourceCooldown       func(sourceID int) bool
	SourceRateLimited    func(sourceID int, model string) bool
	KeyCooldown          func(keyID int) bool
	QuotaCooldown        func(src, sk map[string]any) bool
	CreditExhausted      func(src, sk map[string]any) bool
	CircuitAllow         func(scope string, targetID int) bool
	AccountConcurrency   func(accountID int) int
	ChannelConcurrencyOK func(channelID, limit int) bool
	AccountRPMExceeded   func(accountID int, limit *int) bool
	AccountTPMAllowed    func(accountID int, limit *int) bool
}

// DispatchStats 调度指标注入（按 channel_id；无历史时用中性值 0.5）。
type DispatchStats struct {
	SuccessRate map[int]float64
	LatencyMs   map[int]int
}

// DispatchContext 一次调度执行的上下文（App=nil 时按纯函数替身运行）。
type DispatchContext struct {
	App        *App
	Req        DispatchRequest
	Rand       *rand.Rand
	Config     StrategyConfig
	Now        time.Time
	Sources    []map[string]any
	Accounts   map[int][]map[string]any
	Meta       map[int]map[string]*ModelMeta
	Stats      *DispatchStats
	BoundRoute *SessionRoute
	Hooks      *DispatchHooks
	Excluded   []DispatchExcluded

	excludedSeen map[dispatchExcludedKey]bool
}

type dispatchExcludedKey struct {
	scope  string
	id     int
	reason string
}

// init 补默认值：配置、随机源、时间、元数据、会话绑定。
func (ctx *DispatchContext) init() {
	if ctx.Config.Primary == "" {
		ctx.Config.Primary = StrategyWeighted
	}
	if ctx.Config.WeightSource == "" {
		ctx.Config.WeightSource = WeightSourceChannelThenAccount
	}
	if ctx.Now.IsZero() {
		if ctx.App != nil {
			ctx.Now = ctx.App.Now()
		} else {
			ctx.Now = time.Now()
		}
	}
	if ctx.Rand == nil {
		ctx.Rand = rand.New(rand.NewSource(dispatchSeedOf(ctx.Req)))
	}
	if ctx.Meta == nil && ctx.App != nil {
		ctx.Meta = ctx.App.ModelMetaAll()
	}
	if ctx.BoundRoute == nil && ctx.App != nil && ctx.Req.ClientKeyID > 0 {
		fp := ctx.Req.Fingerprint
		if fp == "" {
			fp = ctx.Req.SessionID
		}
		if fp != "" {
			if res := ctx.App.SessionRouteGet(ctx.Req.ClientKeyID, fp); res.Route.Valid() {
				ctx.BoundRoute = res.Route
			}
		}
	}
}

// exclude 记录一条排除原因（scope+id+reason 去重）。
func (ctx *DispatchContext) exclude(scope string, id int, reason, detail string) {
	if id <= 0 || reason == "" {
		return
	}
	if ctx.excludedSeen == nil {
		ctx.excludedSeen = map[dispatchExcludedKey]bool{}
	}
	k := dispatchExcludedKey{scope: scope, id: id, reason: reason}
	if ctx.excludedSeen[k] {
		return
	}
	ctx.excludedSeen[k] = true
	ctx.Excluded = append(ctx.Excluded, DispatchExcluded{Scope: scope, ID: id, Reason: reason, Detail: detail})
}

// userIDPtr 请求用户 id 指针（0 → nil）。
func (ctx *DispatchContext) userIDPtr() *int {
	if ctx.Req.UserID <= 0 {
		return nil
	}
	id := ctx.Req.UserID
	return &id
}

// ---- 依赖桥接（nil 安全；App 不可用时放行） ----

func (ctx *DispatchContext) circuitAllow(scope string, id int) bool {
	if id <= 0 {
		return true
	}
	if ctx.Hooks != nil && ctx.Hooks.CircuitAllow != nil {
		return ctx.Hooks.CircuitAllow(scope, id)
	}
	if ctx.App == nil {
		return true
	}
	return ctx.App.CircuitAllow(scope, id)
}

func (ctx *DispatchContext) sourceCooldown(id int) bool {
	if id <= 0 {
		return false
	}
	if ctx.Hooks != nil && ctx.Hooks.SourceCooldown != nil {
		return ctx.Hooks.SourceCooldown(id)
	}
	return ctx.App.dispatchSourceCooldown(id)
}

func (ctx *DispatchContext) sourceRateLimited(id int, model string) bool {
	if id <= 0 {
		return false
	}
	if ctx.Hooks != nil && ctx.Hooks.SourceRateLimited != nil {
		return ctx.Hooks.SourceRateLimited(id, model)
	}
	return ctx.App.dispatchSourceRateLimited(id, model)
}

func (ctx *DispatchContext) keyCooldown(id int) bool {
	if id <= 0 {
		return false
	}
	if ctx.Hooks != nil && ctx.Hooks.KeyCooldown != nil {
		return ctx.Hooks.KeyCooldown(id)
	}
	if ctx.App == nil || ctx.App.Redis == nil {
		return false
	}
	return ctx.App.KeyCooldownActive(id)
}

func (ctx *DispatchContext) quotaCooldown(src, sk map[string]any) bool {
	if ctx.Hooks != nil && ctx.Hooks.QuotaCooldown != nil {
		return ctx.Hooks.QuotaCooldown(src, sk)
	}
	if ctx.App == nil || ctx.App.Redis == nil {
		return false
	}
	active, _ := ctx.App.quotaCooldownForAccount(src, sk)
	return active
}

func (ctx *DispatchContext) creditExhausted(src, sk map[string]any) bool {
	if ctx.Hooks != nil && ctx.Hooks.CreditExhausted != nil {
		return ctx.Hooks.CreditExhausted(src, sk)
	}
	if ctx.App == nil || ctx.App.DB == nil || src == nil || sk == nil {
		return false
	}
	st, ok := ctx.App.relayStateOf(src, sk)
	if !ok {
		return false
	}
	return ctx.App.RelayCreditRecover(src, st, ctx.Now) > 0
}

func (ctx *DispatchContext) accountConcurrency(accountID int) int {
	if accountID <= 0 {
		return 0
	}
	if ctx.Hooks != nil && ctx.Hooks.AccountConcurrency != nil {
		return ctx.Hooks.AccountConcurrency(accountID)
	}
	if ctx.App == nil {
		return 0
	}
	return ctx.App.AccountConcurrencyCurrent(accountID)
}

func (ctx *DispatchContext) channelConcurrencyOK(channelID, limit int) bool {
	if channelID <= 0 || limit <= 0 {
		return true
	}
	if ctx.Hooks != nil && ctx.Hooks.ChannelConcurrencyOK != nil {
		return ctx.Hooks.ChannelConcurrencyOK(channelID, limit)
	}
	if ctx.App == nil {
		return true
	}
	token := "dispatch-probe:" + Itoa(channelID) + ":" + Itoa64(ctx.Now.UnixNano())
	if !ctx.App.ChannelConcurrencyAcquire(channelID, limit, token) {
		return false
	}
	ctx.App.ChannelConcurrencyRelease(channelID, token)
	return true
}

func (ctx *DispatchContext) rpmExceeded(accountID int, limit *int) bool {
	if accountID <= 0 || limit == nil || *limit <= 0 {
		return false
	}
	if ctx.Hooks != nil && ctx.Hooks.AccountRPMExceeded != nil {
		return ctx.Hooks.AccountRPMExceeded(accountID, limit)
	}
	if ctx.App == nil {
		return false
	}
	return ctx.App.AccountRPMHit(accountID, limit)
}

func (ctx *DispatchContext) tpmAllowed(accountID int, limit *int) bool {
	if accountID <= 0 || limit == nil || *limit <= 0 {
		return true
	}
	if ctx.Hooks != nil && ctx.Hooks.AccountTPMAllowed != nil {
		return ctx.Hooks.AccountTPMAllowed(accountID, limit)
	}
	if ctx.App == nil {
		return true
	}
	return ctx.App.AccountTPMAllowed(accountID, limit)
}
