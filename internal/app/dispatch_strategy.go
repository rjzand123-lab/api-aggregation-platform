// 调度策略注册表：固定优先级、启用规则与统一管线执行（候选→策略→决策）。
package app

import (
	"sort"
	"strconv"
	"strings"
	"sync"
)

// 固定 Order（数值越小越先执行；配置只能启停/调参，不能改顺序）
const (
	StrategyOrderCapability       = 10
	StrategyOrderManual           = 20
	StrategyOrderSession          = 30
	StrategyOrderTier             = 40
	StrategyOrderHealth           = 50
	StrategyOrderConcurrency      = 60
	StrategyOrderRate             = 70
	StrategyOrderCost             = 80
	StrategyOrderWeighted         = 90
	StrategyOrderRoundRobin       = 100
	StrategyOrderLeastConcurrency = 110
	StrategyOrderLowestLatency    = 120
	StrategyOrderSuccessRate      = 130
)

// 策略名（机器可读）
const (
	StrategyCapability       = "capability"
	StrategyManual           = "manual"
	StrategySession          = "session"
	StrategyTier             = "tier"
	StrategyHealth           = "health"
	StrategyConcurrency      = "concurrency"
	StrategyRate             = "rate"
	StrategyCost             = "cost"
	StrategyWeighted         = "weighted"
	StrategyRoundRobin       = "round_robin"
	StrategyLeastConcurrency = "least_concurrency"
	StrategyLowestLatency    = "lowest_latency"
	StrategySuccessRate      = "success_rate"
)

// 权重来源（settings.dispatch_weight_source）
const (
	WeightSourceChannelThenAccount = "channel_then_account"
	WeightSourceChannel            = "channel"
	WeightSourceAccount            = "account"
)

// Strategy 调度策略接口
type Strategy interface {
	Name() string
	Order() int
	Apply(ctx *DispatchContext, cands []DispatchCandidate) []DispatchCandidate
	Enabled(cfg StrategyConfig) bool
}

// StrategyConfig 调度策略配置：顺序固定，只能启停与调参。
type StrategyConfig struct {
	Primary      string
	WeightSource string
	Disabled     map[string]bool
	ExtraEnabled map[string]bool
}

// filterEnabled 过滤类策略默认启用，仅显式 Disabled 关闭。
func (c StrategyConfig) filterEnabled(name string) bool { return !c.Disabled[name] }

// orderEnabled 排序类策略默认只启用 Primary（默认 weighted）；额外启用走 ExtraEnabled。
func (c StrategyConfig) orderEnabled(name string) bool {
	if c.Disabled[name] {
		return false
	}
	if c.Primary == "" {
		return name == StrategyWeighted
	}
	if c.Primary == name {
		return true
	}
	return c.ExtraEnabled[name]
}

// normalizeDispatchStrategy 归一 dispatch_strategy：未知回退 weighted。
func normalizeDispatchStrategy(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case StrategyCost, "price":
		return StrategyCost
	case StrategyRoundRobin, "roundrobin", "rr":
		return StrategyRoundRobin
	case StrategyLeastConcurrency, "min_concurrency":
		return StrategyLeastConcurrency
	case StrategyLowestLatency, "latency":
		return StrategyLowestLatency
	case StrategySuccessRate, "success", "successrate":
		return StrategySuccessRate
	case StrategyWeighted, "weight", "priority", "":
		return StrategyWeighted
	}
	return StrategyWeighted
}

// normalizeWeightSource 归一 dispatch_weight_source：未知回退 channel_then_account。
func normalizeWeightSource(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "channel":
		return WeightSourceChannel
	case "account":
		return WeightSourceAccount
	}
	return WeightSourceChannelThenAccount
}

var (
	dispatchStrategyMu  sync.RWMutex
	dispatchStrategyReg = map[string]Strategy{}
)

// RegisterDispatchStrategy 注册/替换策略（同名覆盖）；空名忽略。
func RegisterDispatchStrategy(s Strategy) {
	if s == nil || strings.TrimSpace(s.Name()) == "" {
		return
	}
	dispatchStrategyMu.Lock()
	dispatchStrategyReg[s.Name()] = s
	dispatchStrategyMu.Unlock()
}

// DispatchStrategies 返回按 Order 升序的策略快照（同 Order 按名稳定排序）。
func DispatchStrategies() []Strategy {
	dispatchStrategyMu.RLock()
	out := make([]Strategy, 0, len(dispatchStrategyReg))
	for _, s := range dispatchStrategyReg {
		out = append(out, s)
	}
	dispatchStrategyMu.RUnlock()
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order() != out[j].Order() {
			return out[i].Order() < out[j].Order()
		}
		return out[i].Name() < out[j].Name()
	})
	return out
}

// DispatchStrategyNames 返回按 Order 升序的策略名（管理端/调试可查询）。
func DispatchStrategyNames() []string {
	list := DispatchStrategies()
	out := make([]string, 0, len(list))
	for _, s := range list {
		out = append(out, s.Name())
	}
	return out
}

// dispatchStrategy 内建策略实现（函数式 Apply；过滤/排序两类启用语义不同）。
type dispatchStrategy struct {
	name     string
	order    int
	ordering bool
	apply    func(*DispatchContext, []DispatchCandidate) []DispatchCandidate
}

func (s *dispatchStrategy) Name() string { return s.name }
func (s *dispatchStrategy) Order() int   { return s.order }
func (s *dispatchStrategy) Apply(ctx *DispatchContext, cands []DispatchCandidate) []DispatchCandidate {
	return s.apply(ctx, cands)
}
func (s *dispatchStrategy) Enabled(cfg StrategyConfig) bool {
	if s.ordering {
		return cfg.orderEnabled(s.name)
	}
	return cfg.filterEnabled(s.name)
}

func init() {
	for _, s := range builtinDispatchStrategies() {
		RegisterDispatchStrategy(s)
	}
}

// builtinDispatchStrategies 内建策略（Order 固定见常量；RPM/TPM 合并于 70，健康度覆盖熔断/冷却/检查结果）。
func builtinDispatchStrategies() []Strategy {
	return []Strategy{
		&dispatchStrategy{name: StrategyCapability, order: StrategyOrderCapability, apply: applyCapabilityStrategy},
		&dispatchStrategy{name: StrategyManual, order: StrategyOrderManual, apply: applyManualStrategy},
		&dispatchStrategy{name: StrategySession, order: StrategyOrderSession, apply: applySessionStrategy},
		&dispatchStrategy{name: StrategyTier, order: StrategyOrderTier, apply: applyTierStrategy},
		&dispatchStrategy{name: StrategyHealth, order: StrategyOrderHealth, apply: applyHealthStrategy},
		&dispatchStrategy{name: StrategyConcurrency, order: StrategyOrderConcurrency, apply: applyConcurrencyStrategy},
		&dispatchStrategy{name: StrategyRate, order: StrategyOrderRate, apply: applyRateStrategy},
		&dispatchStrategy{name: StrategyCost, order: StrategyOrderCost, ordering: true, apply: applyCostStrategy},
		&dispatchStrategy{name: StrategyWeighted, order: StrategyOrderWeighted, ordering: true, apply: applyWeightedStrategy},
		&dispatchStrategy{name: StrategyRoundRobin, order: StrategyOrderRoundRobin, ordering: true, apply: applyRoundRobinStrategy},
		&dispatchStrategy{name: StrategyLeastConcurrency, order: StrategyOrderLeastConcurrency, ordering: true, apply: applyLeastConcurrencyStrategy},
		&dispatchStrategy{name: StrategyLowestLatency, order: StrategyOrderLowestLatency, ordering: true, apply: applyLowestLatencyStrategy},
		&dispatchStrategy{name: StrategySuccessRate, order: StrategyOrderSuccessRate, ordering: true, apply: applySuccessRateStrategy},
	}
}

// dispatchConfig 从 settings 读调度配置（未知值回退默认）。
func (a *App) dispatchConfig() StrategyConfig {
	primary := StrategyWeighted
	weightSource := WeightSourceChannelThenAccount
	if a != nil {
		primary = normalizeDispatchStrategy(a.SettingGet("dispatch_strategy", StrategyWeighted))
		weightSource = normalizeWeightSource(a.SettingGet("dispatch_weight_source", WeightSourceChannelThenAccount))
	}
	return StrategyConfig{Primary: primary, WeightSource: weightSource}
}

// runDispatch 执行调度管线：候选构建 → 固定顺序策略 → 决策定稿。
func (a *App) runDispatch(ctx *DispatchContext) DispatchDecision {
	ctx.init()
	cands := a.buildDispatchCandidates(ctx)
	names := make([]string, 0, 16)
	for _, st := range DispatchStrategies() {
		if !st.Enabled(ctx.Config) {
			continue
		}
		names = append(names, st.Name())
		next := st.Apply(ctx, cands)
		if next == nil {
			next = []DispatchCandidate{}
		}
		cands = next
	}
	dec := DispatchDecision{
		Candidates: cands, Excluded: ctx.Excluded, Strategy: strings.Join(names, ","),
		RequestID: ctx.Req.RequestID, SessionID: ctx.Req.SessionID,
	}
	if len(cands) > 0 {
		dec.Chosen = dispatchChoiceOf(&cands[0])
		dec.UpstreamModel = cands[0].UpstreamModel
		dec.Reason = dispatchChoiceReason(&cands[0])
		dec.CapabilitySnapshotID = a.dispatchSnapshotID(ctx.Req.PublicModel, dec.Chosen)
	} else {
		dec.Reason = "no_candidate:" + AggregateExcludedReasons(ctx.Excluded)
	}
	return dec
}

// dispatchChoiceOf 候选 → 最终选择。
func dispatchChoiceOf(c *DispatchCandidate) *DispatchChoice {
	if c == nil {
		return nil
	}
	return &DispatchChoice{
		ProviderID: c.ProviderID, ChannelID: c.ChannelID, AccountID: c.AccountID,
		AccountKey: c.AccountKey, Score: c.Score, Strategy: c.Strategy,
		StrategyRank: c.StrategyRank, UpstreamModel: c.UpstreamModel,
		Source: c.Channel, Account: c.Account,
	}
}

// dispatchChoiceReason 选择依据摘要（脱敏：仅 id 与分值）。
func dispatchChoiceReason(c *DispatchCandidate) string {
	if c == nil {
		return ""
	}
	strat := c.Strategy
	if strat == "" {
		strat = StrategyWeighted
	}
	return "strategy=" + strat + " channel=" + Itoa(c.ChannelID) + " account=" + Itoa(c.AccountID) +
		" score=" + strconv.FormatFloat(c.Score, 'f', 4, 64)
}

// dispatchSnapshotID 决策所选渠道×模型的能力快照 id（未命中/关闭=0）。
func (a *App) dispatchSnapshotID(model string, ch *DispatchChoice) int64 {
	model = strings.TrimSpace(model)
	if a == nil || ch == nil || model == "" || ch.Source == nil || ch.ChannelID <= 0 {
		return 0
	}
	id := a.ResolveModelIdentityFor(ch.Source, model)
	return a.SnapshotForIdentity(ch.ChannelID, id)
}
