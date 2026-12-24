// 思考能力缓存的读写：Redis 是加速层（thinkcap:<源>:<模型>），
// model_meta.effort_json 才是权威副本。请求路径只读缓存，不做探测。
// 探测见 thinking_probe.go，落库见 thinking_cap_persist.go。
package app

import (
	"encoding/json"
	"strings"
	"time"
)

// thinkProbeCacheKey 探测结果缓存键（按源+模型）
func thinkProbeCacheKey(sourceID int, model string) string {
	return "thinkcap:" + Itoa(sourceID) + ":" + model
}

// thinkCapCache 序列化形态（ThinkCapability 含 slice，转成可存字符串）
type thinkCapCache struct {
	Form       string `json:"form"`
	CanDisable bool   `json:"can_disable"`
	// CanDisableKnown 区分「测出来是 false」与「没测过」：
	// 没测过时发关闭是安全的，测过 false 才该提前降级。
	CanDisableKnown bool     `json:"can_disable_known,omitempty"`
	Efforts         []string `json:"efforts"`
	DefaultOn       bool     `json:"default_on"`
	ProbedAt        int64    `json:"probed_at"`
}

// CachedThinkCapability 读缓存的探测结果；无缓存返回零值
func (a *App) CachedThinkCapability(sourceID int, model string) ThinkCapability {
	if sourceID <= 0 || model == "" {
		return ThinkCapability{}
	}
	// 未接 Redis 时（单测 / 安装向导阶段）按「无缓存」处理。
	// 与 ModelCapInt 对 a.DB == nil 的处理一致：能力未知是合法状态，不是错误。
	// 改造前这里直接解引用 nil Pool 会 panic，而 ResolveThinkCapability 位于
	// 请求路径上（StripRelayThinkConflicts → 所有 workbuddy/trae 请求）。
	if a.Redis == nil {
		return ThinkCapability{}
	}
	raw, err := a.Redis.Get(thinkProbeCacheKey(sourceID, model))
	if err != nil || strings.TrimSpace(raw) == "" {
		return ThinkCapability{}
	}
	var c thinkCapCache
	if json.Unmarshal([]byte(raw), &c) != nil {
		return ThinkCapability{}
	}
	cap := ThinkCapability{
		Form:            thinkFieldForm(c.Form),
		CanDisable:      c.CanDisable,
		CanDisableKnown: c.CanDisableKnown,
		DefaultOn:       c.DefaultOn,
	}
	for _, e := range c.Efforts {
		cap.Efforts = append(cap.Efforts, Effort(e))
	}
	return cap
}

// thinkCapRedisTTL Redis 那层的有效期。
//
// 它只是**加速层**：真正的权威副本在 model_meta.effort_json（永久）。
// 所以这里给长一点没风险——过期只意味着多读一次库，不意味着结论丢失。
// 取 7 天而不是永久：Redis 是共享实例，留个自动回收的口子。
const thinkCapRedisTTL = 7 * 24 * 3600

// SaveThinkCapability 存探测结果（Redis 加速层 + model_meta 权威副本）
func (a *App) SaveThinkCapability(sourceID int, model string, cap ThinkCapability) {
	if sourceID <= 0 || model == "" || !cap.Known() {
		return
	}
	c := thinkCapCache{
		Form:            string(cap.Form),
		CanDisable:      cap.CanDisable,
		CanDisableKnown: cap.CanDisableKnown,
		DefaultOn:       cap.DefaultOn,
		ProbedAt:        time.Now().Unix(),
	}
	for _, e := range cap.Efforts {
		c.Efforts = append(c.Efforts, string(e))
	}
	// Redis 可能未接（安装向导阶段）或临时不可用：两个方法本身会返回 error，
	// 但 nil Pool 会 panic，必须先判空。结论落库不依赖 Redis，失败照常往下走。
	if b, err := json.Marshal(c); err == nil && a.Redis != nil {
		_ = a.Redis.SetEX(thinkProbeCacheKey(sourceID, model), thinkCapRedisTTL, string(b))
	}
	// 档位集合额外持久化到 model_meta.effort_json：Redis 只保 24h，
	// 而档位是长期能力声明（见 thinking_cap_persist.go 头注释）。
	a.persistEffortJSON(sourceID, model, cap)
}

// ResolveThinkCapability 取该源/模型的思考能力。
// 优先级：Redis 探测缓存 → model_meta 长期声明 → 源配置 → 未知。
// 不做在线探测：那是耗时操作，不能挂在请求路径上。
func (a *App) ResolveThinkCapability(src map[string]any, model string) ThinkCapability {
	// 2026-11-30 修（P1-1）：model 可能是对外别名，而探测缓存与
	// model_meta.effort_json 都按**源内真名**录入。先归一，
	// 否则别名请求永远查不到档位声明，退回「能力未知」并原样透传。
	model = a.CapabilityModelNameFor(src, model)
	if cap := a.CachedThinkCapability(intOf(src, "id"), model); cap.Known() {
		return cap
	}
	// 第二步：model_meta.effort_json 里的长期档位声明。
	//
	// 必须加这条：Redis 探测缓存只保 24h，过期就退回「能力未知」并开始原样
	// 透传客户端参数；effort_json 是持久声明（探测落库 / IDE 快照导入如 Trae），
	// 不读它等于「探测落库了但请求路径看不见」（见 relay_effort_normalize.go）。
	if cap, ok := a.effortJSONCapability(intOf(src, "id"), model); ok {
		return cap
	}
	return CapabilityFromConfig(src)
}
