// 调度引擎入口：强类型请求/决策结构、引擎开关与统一调度入口（候选→策略→决策）。
package app

import (
	"math/rand"
	"strings"
	"time"
)

// 引擎模式（settings.dispatch_engine）
const (
	DispatchModeLegacy  = "legacy"
	DispatchModeEnabled = "enabled"
)

// ManualTarget 手动指定目标：非零字段全部命中才保留（可只指定供应商/渠道/账号）。
type ManualTarget struct {
	ProviderID int
	ChannelID  int
	AccountID  int
	AccountKey string
}

// DispatchRequest 调度请求（来自选源包装与 failover 重新调度）。
type DispatchRequest struct {
	RequestID   string
	ClientKeyID int
	UserID      int
	PublicModel string
	TierMask    *int
	HasVision   bool
	SessionID   string
	ExcludeIDs  []int
	Manual      *ManualTarget
	IsRetry     bool

	// 兼容旧选源上下文与重试扩展（零值等价旧行为）
	KeyType           *int
	RelayAllowed      bool
	ExtraTierMask     int
	TierHint          *int
	Fingerprint       string
	MsgCount          int
	ExcludeAccountIDs []int
	Auto              bool
	ForceChannelID    int
}

// DispatchCandidate 通过过滤的候选（渠道×账号，含评分依据）。
type DispatchCandidate struct {
	ProviderID    int
	ChannelID     int
	AccountID     int
	AccountKey    string
	Score         float64
	StrategyRank  int
	Strategy      string
	ChannelWeight int
	AccountWeight int
	Cost          float64
	LatencyMs     int
	SuccessRate   float64
	Concurrency   int
	UpstreamModel string
	Channel       map[string]any `json:"-"`
	Account       map[string]any `json:"-"`

	rateChecked        bool
	channelConcChecked bool
	healthChecked      bool
}

// DispatchExcluded 被排除的候选（Scope=provider|channel|account；Reason 机器可读）。
type DispatchExcluded struct {
	Scope  string
	ID     int
	Reason string
	Detail string
}

// DispatchChoice 最终选择。
type DispatchChoice struct {
	ProviderID    int
	ChannelID     int
	AccountID     int
	AccountKey    string
	Score         float64
	Strategy      string
	StrategyRank  int
	UpstreamModel string
	Source        map[string]any `json:"-"`
	Account       map[string]any `json:"-"`
}

// DispatchDecision 调度决策（可解释、可审计）。
type DispatchDecision struct {
	Candidates           []DispatchCandidate
	Excluded             []DispatchExcluded
	Chosen               *DispatchChoice
	Strategy             string
	Reason               string
	UpstreamModel        string
	CapabilitySnapshotID int64
	RequestID            string
	SessionID            string
	Failed               bool
}

// DispatchEngineMode 读 dispatch_engine：合法 legacy|enabled，非法回退 legacy。
func (a *App) DispatchEngineMode() string {
	if a == nil {
		return DispatchModeLegacy
	}
	mode := strings.ToLower(strings.TrimSpace(a.SettingGet("dispatch_engine", DispatchModeLegacy)))
	if mode == DispatchModeEnabled {
		return DispatchModeEnabled
	}
	return DispatchModeLegacy
}

// DispatchEnabled 新调度引擎是否启用。
func (a *App) DispatchEnabled() bool { return a.DispatchEngineMode() == DispatchModeEnabled }

// Dispatch 调度入口：候选构建 → 按固定 Order 执行启用策略 → 输出决策。
func (a *App) Dispatch(req DispatchRequest) DispatchDecision {
	return a.runDispatch(a.newDispatchContext(req))
}

// dispatchWithContext 用显式上下文跑调度（测试注入种子/数据；对外只暴露 Dispatch）。
func (a *App) dispatchWithContext(ctx *DispatchContext) DispatchDecision {
	if ctx == nil {
		return DispatchDecision{Reason: "no_candidate:empty_context"}
	}
	return a.runDispatch(ctx)
}

// newDispatchContext 由请求构造上下文：配置、随机源、时间。
func (a *App) newDispatchContext(req DispatchRequest) *DispatchContext {
	return &DispatchContext{
		App:    a,
		Req:    req,
		Config: a.dispatchConfig(),
		Rand:   rand.New(rand.NewSource(dispatchSeedOf(req))),
		Now:    a.Now(),
	}
}

// dispatchSeedOf 默认随机种子（请求标识 + 时间；测试可显式注入 Rand）。
func dispatchSeedOf(req DispatchRequest) int64 {
	return time.Now().UnixNano() ^ int64(len(req.RequestID)*31+len(req.PublicModel)*17+req.ClientKeyID*131+req.UserID*7)
}
