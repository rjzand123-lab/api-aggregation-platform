// 全局会话绑定：结构定义与键名（2026-11-30 整改 · 第一部分）
//
// ## 为什么从「按源绑定」改成「全局绑定」
//
// 改造前键格式（sessionbind_part2.go）：
//
//	sess:{clientKeyID}:{sourceID}:{fingerprint}
//
// 源 ID 掺在键里，导致「换源 = 换键 = 读不到原绑定」。
// 后果（2026-11-30 审计确认）：管理员调整渠道 priority、或新增一个更高
// 优先级的渠道，已绑定会话就会迁移到别的渠道——这违背产品规则：
//
//	同一个有效会话，必须尽可能持续使用首次成功建立的
//	「channel + internal account」组合。
//
// 改造后键格式：
//
//	session_route:{clientKeyID}:{fingerprint}
//
// 渠道与账号作为一个**完整组合**存在值里，不再拆到键上。
// 这样渠道层排序只影响「没有绑定的新会话」，不影响已绑定会话。
//
// ## 为什么源隔离没有丢失
//
// 旧设计掺 sourceID 的目的是「避免 failover 切源时互相覆盖绑定」
// （见旧 sessionbind_part2.go:80-82 注释）。
// 新设计通过**组合原子性**达到同一目的：source_id 与 key_id 必须
// 同时写入、同时校验，禁止出现「源是 A、账号是 B 源的账号」这种半绑定。
//
// 键里仍有 clientKeyID：不同客户端 Key 互不干扰。
package app

import "time"

// SessionRouteKey 全局会话绑定键（不含 aiapi: 前缀，由 Pool 自动加）
//
// 键只含 clientKeyID 与指纹，**不含 sourceID**——这是本次改造的核心。
func SessionRouteKey(clientKeyID int, fingerprint string) string {
	return "session_route:" + itoa(clientKeyID) + ":" + fingerprint
}

// LegacySessionBindKey 旧格式键（只读兼容用，不再写入）
func LegacySessionBindKey(clientKeyID, sourceID int, fingerprint string) string {
	return "sess:" + itoa(clientKeyID) + ":" + itoa(sourceID) + ":" + fingerprint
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
//
// 为什么不能「仅因模型变化」判新会话：产品规则明确禁止。
// 模型名只记 LastModel 供审计，不参与本判定。
func ShouldTreatAsNewSession(bound *SessionRoute, currentMsgCount int) bool {
	if !bound.Valid() || currentMsgCount <= 0 || bound.MessageCount <= 0 {
		return false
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
