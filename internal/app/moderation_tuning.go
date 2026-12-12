// 内容安全判定里允许管理员在后台调整的参数（读取与类型，不含接线）。
package app

import "strings"

// 判定参数的 settings 键名（统一 moderation_ 前缀，与 moderation.go 的键同表）
const (
	SettingModerationBlockMinWeight  = "moderation_block_min_weight"
	SettingModerationAIJudgeTimeout  = "moderation_ai_judge_timeout_ms"
	SettingModerationAIContextRunes  = "moderation_ai_context_runes"
	SettingModerationCircuitTTLMin   = "moderation_circuit_ttl_min"
	SettingModerationAIEnabled       = "moderation_ai_enabled"
	SettingModerationAIModelTierMin  = "moderation_ai_model_tier_min"
	SettingModerationAIModelTierMax  = "moderation_ai_model_tier_max"
	SettingModerationAIModelOverride = "moderation_ai_model_override"
)

// 默认值。各项与接线前代码里的硬编码常量逐一对齐，保证「不配 = 不变」：
// 6 来自 ModerationBlockMinWeight，360 分来自 moderationCircuitTTL 的 6 小时，
// AI 相关三项是新增能力，默认关闭，开了也不改变现有判定结果。
const (
	DefaultModerationBlockMinWeight  = 6
	DefaultModerationAIJudgeTimeout  = 3000
	DefaultModerationAIContextRunes  = 1500
	DefaultModerationCircuitTTLMin   = 360
	DefaultModerationAIEnabled       = false
	DefaultModerationAIModelTierMin  = 0
	DefaultModerationAIModelTierMax  = TierMax
	DefaultModerationAIModelOverride = ""
)

// 合法区间（越界一律钳到边界值，不静默接受）
const (
	MinModerationBlockMinWeight = 1
	MaxModerationBlockMinWeight = 20
	MinModerationAIJudgeTimeout = 200
	MaxModerationAIJudgeTimeout = 10000
	MinModerationAIContextRunes = 200
	MaxModerationAIContextRunes = 8000
	MinModerationCircuitTTLMin  = 5
	MaxModerationCircuitTTLMin  = 1440
)

// ModerationTuning 内容安全判定里允许管理员调整的参数（带默认值）。
type ModerationTuning struct {
	BlockMinWeight   int    // 拦截线：命中的单条规则权重达到多少才拦（默认 6）
	AIJudgeTimeoutMs int    // AI 判定最长等待（默认 2000）
	AIContextRunes   int    // 送判时命中处前后各取多少 rune（默认 1500）
	CircuitTTLMin    int    // 会话熔断时长（分钟，默认 360）
	AIEnabled        bool   // 是否启用 AI 二次判定（默认 false，先不接线）
	AIModelTierMin   int    // AI 判定允许的最低档位（默认 0 = 不限）
	AIModelTierMax   int    // AI 判定允许的最高档位（默认 3）
	AIModelOverride  string // 指定模型（空 = 自动挑）
}

// ModerationTuningDefaults 全部取默认值（后台首屏与单测共用同一处）
func ModerationTuningDefaults() ModerationTuning {
	return ModerationTuning{
		BlockMinWeight:   DefaultModerationBlockMinWeight,
		AIJudgeTimeoutMs: DefaultModerationAIJudgeTimeout,
		AIContextRunes:   DefaultModerationAIContextRunes,
		CircuitTTLMin:    DefaultModerationCircuitTTLMin,
		AIEnabled:        DefaultModerationAIEnabled,
		AIModelTierMin:   DefaultModerationAIModelTierMin,
		AIModelTierMax:   DefaultModerationAIModelTierMax,
		AIModelOverride:  DefaultModerationAIModelOverride,
	}
}

// clampModerationInt 把 v 钳到 [lo, hi]；调用方负责保证 lo <= hi。
func clampModerationInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ModerationTuningLoad 从 settings 读，缺项用默认值；越界钳到合法范围。
//
// AI 档位是唯一例外：越界钳位，但 Min > Max 属于自相矛盾的配置（无论怎么钳
// 都有一项不生效），回退两项默认值而不是硬取一个方向。
func (a *App) ModerationTuningLoad() ModerationTuning {
	t := ModerationTuningDefaults()

	// 整数一律走 SettingInt：空值与非数字都落回默认，不存在「坏值变 0」
	t.BlockMinWeight = clampModerationInt(
		a.SettingInt(SettingModerationBlockMinWeight, DefaultModerationBlockMinWeight),
		MinModerationBlockMinWeight, MaxModerationBlockMinWeight)
	t.AIJudgeTimeoutMs = clampModerationInt(
		a.SettingInt(SettingModerationAIJudgeTimeout, DefaultModerationAIJudgeTimeout),
		MinModerationAIJudgeTimeout, MaxModerationAIJudgeTimeout)
	t.AIContextRunes = clampModerationInt(
		a.SettingInt(SettingModerationAIContextRunes, DefaultModerationAIContextRunes),
		MinModerationAIContextRunes, MaxModerationAIContextRunes)
	t.CircuitTTLMin = clampModerationInt(
		a.SettingInt(SettingModerationCircuitTTLMin, DefaultModerationCircuitTTLMin),
		MinModerationCircuitTTLMin, MaxModerationCircuitTTLMin)

	// 开关口径与其它 moderation 开关一致：1 = 开，其余都算关
	t.AIEnabled = a.SettingInt(SettingModerationAIEnabled, BoolInt(DefaultModerationAIEnabled)) == 1

	t.AIModelTierMin = clampModerationInt(
		a.SettingInt(SettingModerationAIModelTierMin, DefaultModerationAIModelTierMin), 0, TierMax)
	t.AIModelTierMax = clampModerationInt(
		a.SettingInt(SettingModerationAIModelTierMax, DefaultModerationAIModelTierMax), 0, TierMax)
	if t.AIModelTierMin > t.AIModelTierMax {
		t.AIModelTierMin = DefaultModerationAIModelTierMin
		t.AIModelTierMax = DefaultModerationAIModelTierMax
	}

	// 模型名只做空白清理：它最终是查表用的键，猜格式会造出「配了但查不到」
	t.AIModelOverride = strings.TrimSpace(a.SettingGet(SettingModerationAIModelOverride, DefaultModerationAIModelOverride))
	return t
}
