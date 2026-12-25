// 全局会话绑定：结构定义与键名（2026-11-30 整改 · 第一部分）
//
// ## 为什么从「按源绑定」改成「全局绑定」
//
// 详细决策记录已移入知识库与提交说明。
package app

import "time"

// SessionRouteKey 全局会话绑定键（不含 aiapi: 前缀，由 Pool 自动加）
//
// 键只含 clientKeyID 与指纹，**不含 sourceID**——这是本次改造的核心。
func SessionRouteKey(clientKeyID int, fingerprint string) string {
	return "session_route:" + Itoa(clientKeyID) + ":" + fingerprint
}

// SessionRouteVersion 绑定结构版本号
//
// 用途：将来字段变更时可据此识别老数据并降级处理，
// 不必一次性清空所有生产绑定。
const SessionRouteVersion = 1

// 迁移原因（写入 binding.MigrationReason，供审计与排查）
const (
	// MigrateReasonNone 未迁移（正常命中）
	MigrateReasonNone = ""
	// MigrateReasonKeyGone 原账号被禁用/删除
	MigrateReasonKeyGone = "key_gone"
	// MigrateReasonKeyQuota 原账号额度耗尽
	MigrateReasonKeyQuota = "key_quota_exhausted"
	// MigrateReasonKeyCredit 原账号积分用完
	MigrateReasonKeyCredit = "key_credit_exhausted"
	// MigrateReasonSourceGone 原渠道被禁用/不可用
	MigrateReasonSourceGone = "source_gone"
	// MigrateReasonSourceNoModel 原渠道不支持本次模型
	MigrateReasonSourceNoModel = "source_unsupported_model"
	// MigrateReasonNoKeyLeft 原渠道内无其他可用账号
	MigrateReasonNoKeyLeft = "source_no_key_left"
	// MigrateReasonLegacy 从旧格式键迁移而来
	MigrateReasonLegacy = "legacy_migrated"
)

// 迁移/失效原因（阶段 4 定稿枚举，与调度器排除原因、session_bindings.invalidated_reason 共用）
//
// 上面的 MigrateReasonKeyQuota / MigrateReasonKeyCredit / MigrateReasonSourceNoModel
// 是改造前的历史取值，只用于读取旧 Redis 绑定里的 MigrationReason；新写入统一用下列取值。
const (
	// MigrateReasonQuotaExhausted 账号额度耗尽
	MigrateReasonQuotaExhausted = "quota"
	// MigrateReasonCreditExhausted 账号积分用完
	MigrateReasonCreditExhausted = "credit"
	// MigrateReasonModelUnsupported 渠道不支持本次模型
	MigrateReasonModelUnsupported = "unsupported_model"
	// MigrateReasonCircuitOpen 渠道或账号熔断打开
	MigrateReasonCircuitOpen = "circuit_open"
	// MigrateReasonExpired 绑定过期
	MigrateReasonExpired = "expired"
	// MigrateReasonAccountDisabled 账号被禁用
	MigrateReasonAccountDisabled = "disabled"
	// MigrateReasonAccountExpired 账号有效期已过
	MigrateReasonAccountExpired = "account_expired"
	// MigrateReasonNewSession 消息数回退等判定为新会话
	MigrateReasonNewSession = "new_session"
)

// MigrateReasonLabel 迁移/失效原因的中文展示文案（管理端与日志用）
func MigrateReasonLabel(reason string) string {
	switch reason {
	case MigrateReasonNone:
		return "未迁移"
	case MigrateReasonKeyGone:
		return "账号已删除"
	case MigrateReasonKeyQuota, MigrateReasonQuotaExhausted:
		return "账号额度耗尽"
	case MigrateReasonKeyCredit, MigrateReasonCreditExhausted:
		return "账号积分用完"
	case MigrateReasonSourceGone:
		return "渠道不可用"
	case MigrateReasonSourceNoModel, MigrateReasonModelUnsupported:
		return "渠道不支持该模型"
	case MigrateReasonNoKeyLeft:
		return "渠道无可用账号"
	case MigrateReasonLegacy:
		return "旧绑定兼容迁移"
	case MigrateReasonCircuitOpen:
		return "渠道或账号熔断"
	case MigrateReasonExpired:
		return "绑定过期"
	case MigrateReasonAccountDisabled:
		return "账号已禁用"
	case MigrateReasonAccountExpired:
		return "账号已过期"
	case MigrateReasonNewSession:
		return "判定为新会话"
	}
	return reason
}

// SessionRoute 全局会话绑定
//
// SourceID 与 KeyID 必须成对有效：任一为 0 都视为无绑定。
// 这个不变式由 Valid() 强制，并在写入侧（Lua）再校验一次。
type SessionRoute struct {
	// Version 结构版本（见 SessionRouteVersion）
	Version int `json:"version"`
	// Generation 代数，每次成功写入 +1
	//
	// 并发控制的核心：CAS 更新必须带期望 generation，
	// 防止「慢请求完成后覆盖快请求刚写的新绑定」。
	Generation int64 `json:"generation"`
	// SourceID 渠道 id（api_sources.id）
	SourceID int `json:"source_id"`
	// KeyID 账号 id（source_keys.id）
	KeyID int `json:"key_id"`
	// MessageCount 建立/更新绑定时的 messages 条数
	//
	// 用途：明显回退时判定为新会话（沿用旧机制，见 ShouldTreatAsNewSession）。
	MessageCount int `json:"message_count"`
	// LastModel 最近一次成功的模型名（**仅审计用，不作为绑定条件**）
	//
	// 为什么不能作为绑定条件：产品规则要求「同一会话切换模型时，
	// 如果原渠道和账号支持新模型，必须继续使用原组合」。
	LastModel string `json:"last_model"`
	// BoundAt 首次建立时间（Unix 秒）
	BoundAt int64 `json:"bound_at"`
	// LastSuccessAt 最近一次成功时间（Unix 秒）
	LastSuccessAt int64 `json:"last_success_at"`
	// MigrationReason 最近一次迁移原因（空 = 未迁移过）
	MigrationReason string `json:"migration_reason"`
	// PrevSourceID/PrevKeyID 迁移前的组合（仅审计）
	PrevSourceID int `json:"prev_source_id"`
	PrevKeyID    int `json:"prev_key_id"`
	// SessionID 归一化会话 ID（阶段 4；旧 JSON 缺失时为空）
	SessionID string `json:"session_id,omitempty"`
	// Source 会话 ID 来源标识（见 SessionSource* 常量）
	Source string `json:"source,omitempty"`
	// ProviderID 供应商 id（审计用，旧 JSON 缺失为 0）
	ProviderID int `json:"provider_id,omitempty"`
	// AccountKey 账号稳定标识（source_keys.account_key）
	AccountKey string `json:"account_key,omitempty"`
	// UpstreamModel 最近成功使用的上游模型名
	UpstreamModel string `json:"upstream_model,omitempty"`
	// PublicModel 客户端请求的公共模型名
	PublicModel string `json:"public_model,omitempty"`
	// CapabilitySnapshotID 能力快照 id（0 = 未记录）
	CapabilitySnapshotID int64 `json:"capability_snapshot_id,omitempty"`
	// ExpiresAt 绑定过期时间（Unix 秒，0 = 未知/沿用 TTL）
	ExpiresAt int64 `json:"expires_at,omitempty"`
	// InvalidatedReason 失效/迁移原因（与 MigrationReason 同值，供审计对齐）
	InvalidatedReason string `json:"invalidated_reason,omitempty"`
}

// Valid 绑定是否可用（渠道与账号必须成对存在）
func (r *SessionRoute) Valid() bool {
	return r != nil && r.SourceID > 0 && r.KeyID > 0
}

// SessionRouteGetResult 读取绑定的结果
type SessionRouteGetResult struct {
	// Route 绑定内容（nil = 无绑定）
	Route *SessionRoute
	// FromLegacy 是否来自旧格式键的兼容迁移
	FromLegacy bool
	// LegacyConflict 发现多个不同渠道的旧绑定，无法自动决策
	//
	// 此时不猜测、不覆盖：返回空绑定让调用方按新会话调度，
	// 并把候选组合记录到日志供人工裁决。
	LegacyConflict bool
	// LegacyCandidates 冲突时发现的旧组合（供日志）
	LegacyCandidates []SessionRoute
}

// ShouldTreatAsNewSession 消息数明显回退 → 判定为新会话
//
// 沿用旧机制（sessionbind_part2.go 的 msgCount 回退判定）：
// 同一段对话 messages 只增不减，回退说明用户开了新对话。
// 详细决策记录已移入知识库与提交说明。
func ShouldTreatAsNewSession(bound *SessionRoute, currentMsgCount int) bool {
	if !bound.Valid() || currentMsgCount <= 0 || bound.MessageCount <= 0 {
		return false
	}
	if bound.ExpiresAt > 0 && time.Now().Unix() > bound.ExpiresAt {
		return true
	}
	return currentMsgCount < bound.MessageCount
}

// newSessionRoute 构造一条新绑定
func newSessionRoute(sourceID, keyID, msgCount int, model string, now time.Time) *SessionRoute {
	ts := now.Unix()
	return &SessionRoute{
		Version:       SessionRouteVersion,
		Generation:    1,
		SourceID:      sourceID,
		KeyID:         keyID,
		MessageCount:  msgCount,
		LastModel:     model,
		BoundAt:       ts,
		LastSuccessAt: ts,
	}
}

// migratedSessionRoute 由旧绑定或迁移动作构造新绑定
func migratedSessionRoute(prev *SessionRoute, sourceID, keyID, msgCount int, model, reason string, now time.Time) *SessionRoute {
	ts := now.Unix()
	gen := int64(1)
	boundAt := ts
	if prev != nil {
		gen = prev.Generation + 1
		if prev.BoundAt > 0 {
			boundAt = prev.BoundAt
		}
	}
	r := &SessionRoute{
		Version:         SessionRouteVersion,
		Generation:      gen,
		SourceID:        sourceID,
		KeyID:           keyID,
		MessageCount:    msgCount,
		LastModel:       model,
		BoundAt:         boundAt,
		LastSuccessAt:   ts,
		MigrationReason: reason,
	}
	if prev != nil && prev.Valid() {
		r.PrevSourceID = prev.SourceID
		r.PrevKeyID = prev.KeyID
	}
	return r
}

// SessionBindingHost 会话绑定的统一判定结果（选源层与账号层共用同一函数）。
type SessionBindingHost struct {
	// Route 参与判定的绑定
	Route *SessionRoute
	// MsgCount 本次请求 messages 条数
	MsgCount int
	// NewSession 是否判定为新会话（消息数回退 / 绑定过期）
	NewSession bool
	// Reason 判定原因（MigrateReasonNewSession / MigrateReasonExpired；空 = 沿用绑定）
	Reason string
}

// Usable 绑定是否可继续沿用（有效且未被判为新会话）
func (h SessionBindingHost) Usable() bool {
	return h.Route.Valid() && !h.NewSession
}

// ResolveSessionBindingHost 会话绑定判定的唯一入口。
//
// ResolveBoundSource（选源层）、boundKeyForRequest/BindForCurrentRequest（账号层）
// 与 sessionLockedState（切源判定）必须全部调用本函数，禁止各自再写一份
// 「是否新会话」判断，否则同一请求会在两层得到相反结论。
func (a *App) ResolveSessionBindingHost(route *SessionRoute, msgCount int) SessionBindingHost {
	h := SessionBindingHost{Route: route, MsgCount: msgCount}
	if !route.Valid() {
		return h
	}
	if route.ExpiresAt > 0 && a.Now().Unix() > route.ExpiresAt {
		h.NewSession = true
		h.Reason = MigrateReasonExpired
		return h
	}
	if ShouldTreatAsNewSession(route, msgCount) {
		h.NewSession = true
		h.Reason = MigrateReasonNewSession
		return h
	}
	return h
}
